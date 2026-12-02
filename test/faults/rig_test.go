// Package faults runs the real agos program against a fake rtorrent that
// freezes, loses replies, refuses connections and restarts, and judges what is
// left from the outside: the HTTP API, the event stream, the activity log, and
// the fake rtorrent's own state. Nothing here reaches into Agos's packages
// except to share the shapes of its JSON.
package faults

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/client"
	qfake "getagos.app/agos/internal/qbit/fake"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt/fake"
)

var agosBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "agos-faults")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	agosBin = filepath.Join(dir, "agos")
	build := exec.Command("go", "build", "-o", agosBin, "getagos.app/agos/cmd/agos")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "building agos:", err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	fmt.Printf("faults: %d scenarios: %d passed, %d failed, %d skipped\n", ran.Load(), passed.Load(), failed.Load(), skipped.Load())
	os.RemoveAll(dir)
	os.Exit(code)
}

const (
	callTimeout = "1s"
	downloads   = "/data/downloads"
	library     = "/data/library"
	library2    = "/vol2/library" // another disk: a move there is a copy
)

// rig is one fake torrent client (rtorrent, or qBittorrent when built with
// withQBittorrent), one running agos and a watcher on its event stream.
type rig struct {
	t        *testing.T
	rt       *fake.Server  // nil for a qBittorrent rig
	qbt      *qfake.Server // nil for an rtorrent rig
	qbtPass  string        // the password Agos is given
	passFile string        // when set, Agos reads the password from this file
	data     string
	listen   string
	logf     string
	hc       *http.Client
	obs      *observer

	mu     sync.Mutex
	cmd    *exec.Cmd
	exited chan struct{}
}

func freePort(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

var ran, passed, failed, skipped atomic.Int64

// newRig starts one scenario's fake rtorrent and agos. Each scenario makes one,
// which is also how the suite counts its scenarios.
func newRig(t *testing.T, opts ...rigOption) *rig {
	t.Helper()
	ran.Add(1)
	t.Cleanup(func() {
		switch {
		case t.Skipped():
			skipped.Add(1)
		case t.Failed():
			failed.Add(1)
		default:
			passed.Add(1)
		}
	})
	jar, _ := cookiejar.New(nil)
	r := &rig{t: t, data: t.TempDir(), listen: freePort(t), hc: &http.Client{Jar: jar, Timeout: 20 * time.Second}}
	r.logf = filepath.Join(r.data, "agos.log")
	for _, o := range opts {
		o(r)
	}
	if r.qbt == nil {
		r.rt = fake.New(t)
		fs := r.rt.FS
		fs.Mount("/data", 1)
		fs.Mount("/vol2", 2)
		fs.MkdirAll(downloads)
		fs.MkdirAll(library)
		fs.MkdirAll(library2)
		fs.SetDisk("/data", 4_000_000, 3_000_000)
		fs.SetDisk("/vol2", 4_000_000, 3_000_000)
		r.rt.SetDefaultDir(downloads)
	} else {
		t.Cleanup(r.qbt.Close)
	}
	r.startAgos()
	t.Cleanup(func() {
		if t.Failed() {
			if b, err := os.ReadFile(r.logf); err == nil {
				if len(b) > 6000 {
					b = b[len(b)-6000:]
				}
				t.Logf("agos log (tail):\n%s", b)
			}
		}
		r.stopAgos()
	})
	// First visit: create the login.
	r.post("/api/setup", map[string]string{"name": "tester", "password": "a-long-test-password"}, http.StatusOK)
	r.obs = newObserver(r)
	return r
}

func (r *rig) base() string { return "http://" + r.listen }

// startAgos starts the program (again, after a stop or a kill) on the same
// data folder and waits until it answers.
func (r *rig) startAgos() {
	r.t.Helper()
	args := []string{"--listen", r.listen, "--data", filepath.Join(r.data, "db"), "--poll", "200ms", "--timeout", callTimeout}
	var env []string
	if r.qbt != nil {
		args = append(args, "--qbittorrent", r.qbt.URL(), "--qbittorrent-user", qbtUser)
		if r.passFile != "" {
			args = append(args, "--qbittorrent-password-file", r.passFile)
		} else {
			env = append(os.Environ(), "AGOS_QBITTORRENT_PASSWORD="+r.qbtPass)
		}
	} else {
		network, addr := r.rt.Addr()
		args = append(args, "--rtorrent", network+":"+addr)
	}
	cmd := exec.Command(agosBin, args...)
	cmd.Env = env
	logf, err := os.OpenFile(r.logf, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		r.t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); logf.Close(); close(exited) }()
	r.mu.Lock()
	r.cmd, r.exited = cmd, exited
	r.mu.Unlock()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if resp, err := http.Get(r.base() + "/healthz"); err == nil {
			resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatal("agos did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// killAgos ends the program at once, as a crash or a power cut does. Safe to
// call from the fake's goroutine.
func (r *rig) killAgos() {
	r.mu.Lock()
	cmd, exited := r.cmd, r.exited
	r.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Kill()
		<-exited
	}
}

func (r *rig) stopAgos() {
	r.mu.Lock()
	cmd, exited := r.cmd, r.exited
	r.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	select {
	case <-exited:
		return
	default:
	}
	cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		<-exited
	}
}

func (r *rig) agosRunning() bool {
	r.mu.Lock()
	exited := r.exited
	r.mu.Unlock()
	select {
	case <-exited:
		return false
	default:
		return true
	}
}

// signIn is for after a restart that lost nothing: the session cookie is in
// the database, so it still works.

func (r *rig) do(method, path string, body io.Reader, ctype string) (*http.Response, []byte) {
	r.t.Helper()
	req, err := http.NewRequest(method, r.base()+path, body)
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("X-Agos", "1")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := r.hc.Do(req)
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (r *rig) post(path string, v any, want int) []byte {
	r.t.Helper()
	b, _ := json.Marshal(v)
	resp, out := r.do("POST", path, bytes.NewReader(b), "application/json")
	if resp.StatusCode != want {
		r.t.Fatalf("POST %s: status %d, want %d: %s", path, resp.StatusCode, want, out)
	}
	return out
}

// postRaw sends JSON and returns the answer whatever its status.
func (r *rig) postRaw(path string, v any) (*http.Response, []byte) {
	r.t.Helper()
	b, _ := json.Marshal(v)
	return r.do("POST", path, bytes.NewReader(b), "application/json")
}

// act sends one action request and returns the ids of the actions it queued.
func (r *rig) act(kind string, hashes []string, extra map[string]any) []string {
	r.t.Helper()
	req := map[string]any{"kind": kind, "hashes": hashes}
	for k, v := range extra {
		req[k] = v
	}
	var out struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(r.post("/api/actions", req, http.StatusAccepted), &out); err != nil {
		r.t.Fatal(err)
	}
	return out.IDs
}

// addMagnet asks Agos to add a torrent by magnet link.
func (r *rig) addMagnet(hash, name, label string) {
	r.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("links", "magnet:?xt=urn:btih:"+strings.ToLower(hash)+"&dn="+url.QueryEscape(name))
	if label != "" {
		mw.WriteField("label", label)
	}
	mw.Close()
	resp, out := r.do("POST", "/api/torrents", &buf, mw.FormDataContentType())
	if resp.StatusCode != http.StatusOK {
		r.t.Fatalf("add: status %d: %s", resp.StatusCode, out)
	}
	if !strings.Contains(string(out), `"added"`) {
		r.t.Fatalf("add was not accepted: %s", out)
	}
}

type activityItem struct {
	ID     int64  `json:"id"`
	Kind   string `json:"kind"`
	Hash   string `json:"hash"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// activity lists the activity log rows of these kinds (all kinds if none),
// newest first, for a torrent (any if hash is empty).
func (r *rig) activity(hash string, kinds ...string) []activityItem {
	r.t.Helper()
	q := url.Values{"limit": {"200"}}
	if hash != "" {
		q.Set("hash", hash)
	}
	if len(kinds) > 0 {
		q.Set("kinds", strings.Join(kinds, ","))
	}
	resp, out := r.do("GET", "/api/activity?"+q.Encode(), nil, "")
	if resp.StatusCode != http.StatusOK {
		r.t.Fatalf("activity: %d %s", resp.StatusCode, out)
	}
	var body struct {
		Items []activityItem `json:"items"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		r.t.Fatalf("activity: %v: %s", err, out)
	}
	return body.Items
}

// seed puts a finished one-file torrent, and its file, into the fake rtorrent
// and waits until Agos lists it.
func (r *rig) seed(hash, name string, active bool) {
	r.t.Helper()
	path := downloads + "/" + name
	if err := r.rt.FS.WriteFile(path, 100); err != nil {
		r.t.Fatal(err)
	}
	r.rt.Add(fake.T{Hash: hash, Name: name, Custom: map[string]string{"agos": "1"}, Directory: downloads, BasePath: path,
		Size: 100, Done: 100, Complete: true, Active: active,
		FileList: []fake.File{{Path: name, Size: 100, Done: 100, Priority: 1}}})
	r.obs.until(10*time.Second, "Agos lists "+name, func(v *view) bool { _, ok := v.torrents[hash]; return ok })
}

// --- the event stream ---

type view struct {
	torrents  map[string]client.Torrent
	rtOK      bool
	reason    string // why the client is not answering, when it says ("signin_refused")
	sawDown   int    // times rtOK went from true to false
	sawUp     int    // times it went from false to true
	snapshots int
	attention []attention.Item
	actions   map[string]queue.Update // the latest state of every action seen
	pending   int
	lastEvent time.Time
}

type observer struct {
	r    *rig
	mu   sync.Mutex
	v    view
	stop chan struct{}
}

func newObserver(r *rig) *observer {
	o := &observer{r: r, stop: make(chan struct{}), v: view{torrents: map[string]client.Torrent{}, actions: map[string]queue.Update{}}}
	go o.run()
	r.t.Cleanup(func() { close(o.stop) })
	o.until(15*time.Second, "the first snapshot", func(v *view) bool { return v.snapshots > 0 })
	return o
}

func (o *observer) run() {
	for {
		select {
		case <-o.stop:
			return
		default:
		}
		o.once()
		select {
		case <-o.stop:
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (o *observer) once() {
	req, _ := http.NewRequest("GET", o.r.base()+"/api/events", nil)
	req.Header.Set("X-Agos", "1")
	// A client without a timeout: the stream is meant to stay open.
	c := &http.Client{Jar: o.r.hc.Jar}
	resp, err := c.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	go func() { <-o.stop; resp.Body.Close() }()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var event string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			o.apply(event, []byte(strings.TrimPrefix(line, "data: ")))
		}
	}
}

func (o *observer) apply(event string, data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	v := &o.v
	v.lastEvent = time.Now()
	setOK := func(ok bool) {
		if v.snapshots > 0 || event == "patch" {
			if v.rtOK && !ok {
				v.sawDown++
			}
			if !v.rtOK && ok {
				v.sawUp++
			}
		}
		v.rtOK = ok
	}
	switch event {
	case "snapshot":
		var m struct {
			Torrents []client.Torrent `json:"torrents"`
			RtOK     bool             `json:"rtOK"`
			Reason   string           `json:"reason"`
			Pending  []queue.Update   `json:"pending"`
		}
		if json.Unmarshal(data, &m) != nil {
			return
		}
		v.torrents = map[string]client.Torrent{}
		for _, t := range m.Torrents {
			v.torrents[t.Hash] = t
		}
		setOK(m.RtOK)
		v.reason = m.Reason
		v.snapshots++
		v.pending = len(m.Pending)
		for _, a := range m.Pending {
			v.actions[a.ID] = a
		}
	case "patch":
		var m struct {
			Upsert []client.Torrent `json:"upsert"`
			Remove []string         `json:"remove"`
			RtOK   bool             `json:"rtOK"`
			Reason string           `json:"reason"`
		}
		if json.Unmarshal(data, &m) != nil {
			return
		}
		v.reason = m.Reason
		for _, t := range m.Upsert {
			v.torrents[t.Hash] = t
		}
		for _, h := range m.Remove {
			delete(v.torrents, h)
		}
		setOK(m.RtOK)
	case "action":
		var a queue.Update
		if json.Unmarshal(data, &a) != nil {
			return
		}
		v.actions[a.ID] = a
		n := 0
		for _, x := range v.actions {
			if x.State == queue.StatePending || x.State == queue.StateRunning {
				n++
			}
		}
		v.pending = n
	case "attention":
		var items []attention.Item
		if json.Unmarshal(data, &items) == nil {
			v.attention = items
		}
	}
}

// until waits for cond, which sees a consistent copy of the view, or fails the test.
func (o *observer) until(d time.Duration, what string, cond func(*view) bool) {
	o.r.t.Helper()
	if !o.wait(d, cond) {
		o.r.t.Fatalf("timed out after %v waiting for: %s\n%s", d, what, o.dump())
	}
}

func (o *observer) wait(d time.Duration, cond func(*view) bool) bool {
	deadline := time.Now().Add(d)
	for {
		o.mu.Lock()
		ok := cond(&o.v)
		o.mu.Unlock()
		if ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func (o *observer) snapshot() view {
	o.mu.Lock()
	defer o.mu.Unlock()
	v := o.v
	v.torrents = map[string]client.Torrent{}
	for k, t := range o.v.torrents {
		v.torrents[k] = t
	}
	v.actions = map[string]queue.Update{}
	for k, a := range o.v.actions {
		v.actions[k] = a
	}
	v.attention = append([]attention.Item(nil), o.v.attention...)
	return v
}

func (o *observer) dump() string {
	v := o.snapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "view: rtOK=%v pending=%d torrents=%d attention=%+v\n", v.rtOK, v.pending, len(v.torrents), v.attention)
	for id, a := range v.actions {
		fmt.Fprintf(&b, "  action %s %s %q state=%s attempts=%d err=%q\n", id, a.Kind, a.Label, a.State, a.Attempts, a.Error)
	}
	return b.String()
}

// finished waits for every action id to end and returns their final states.
func (r *rig) finished(d time.Duration, ids ...string) map[string]queue.Update {
	r.t.Helper()
	r.obs.until(d, fmt.Sprint("actions ", ids, " to finish"), func(v *view) bool {
		for _, id := range ids {
			a, ok := v.actions[id]
			if !ok || (a.State != queue.StateDone && a.State != queue.StateFailed) {
				return false
			}
		}
		return true
	})
	v := r.obs.snapshot()
	out := map[string]queue.Update{}
	for _, id := range ids {
		out[id] = v.actions[id]
	}
	return out
}

func (r *rig) mustAllDone(ups map[string]queue.Update) {
	r.t.Helper()
	for id, a := range ups {
		if a.State != queue.StateDone {
			r.t.Errorf("action %s (%s) ended %s: %q", id, a.Label, a.State, a.Error)
		}
	}
}

func count(items []activityItem, kind string) int {
	n := 0
	for _, it := range items {
		if it.Kind == kind {
			n++
		}
	}
	return n
}

// hashN makes a 40-character hash from a number, as rtorrent shows it.
func hashN(n int) string { return fmt.Sprintf("%040X", n) }

// A rigOption changes how newRig builds the rig. With none, the rig runs
// against the fake rtorrent.
type rigOption func(*rig)

const (
	qbtUser    = "admin"
	qbtDefault = "qbt-test-password-7f3a91"
)

// withQBittorrent runs Agos against the fake qBittorrent that reports this
// Web API version, which asks for qbtUser and qbtDefault, the password Agos is
// given unless an option says otherwise.
func withQBittorrent(apiVersion string) rigOption {
	return func(r *rig) {
		r.qbt = qfake.New(apiVersion)
		r.qbt.SetLogin(qbtUser, qbtDefault)
		r.qbtPass = qbtDefault
	}
}

// withPasswordGiven makes Agos start with a password other than the one the
// fake accepts (a qBittorrent rig only).
func withPasswordGiven(p string) rigOption { return func(r *rig) { r.qbtPass = p } }

// withPasswordFile makes Agos read the password from a file instead of the
// environment (a qBittorrent rig only).
func withPasswordFile() rigOption {
	return func(r *rig) {
		r.passFile = filepath.Join(r.data, "qbt-password")
		if err := os.WriteFile(r.passFile, []byte(r.qbtPass+"\n"), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
}
