package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	clientpkg "getagos.app/agos/internal/client"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/crypto/bcrypt"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/state"
)

const (
	testName = "tala"
	testPass = "correct horse battery"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type env struct {
	t      *testing.T
	fake   *fake.Server
	client *rt.Client
	db     *db.DB
	store  *state.Store
	queue  *queue.Queue
	auth   *auth.Service
	clock  *testClock
	mover  *mover.Mover
	srv    *httptest.Server
	cookie *http.Cookie
}

var testStatic = fstest.MapFS{
	"index.html":         {Data: []byte("<html>index</html>")},
	"favicon.svg":        {Data: []byte("<svg/>")},
	"assets/app-abc.js":  {Data: []byte("console.log(1)")},
	"assets/app-abc.css": {Data: []byte("a{}")},
}

func newEnv(t *testing.T, mods ...func(*Deps)) *env { return newEnvFake(t, nil, mods...) }

// newEnvFake is newEnv with options for the fake rtorrent.
func newEnvFake(t *testing.T, fakeOpts []fake.Option, mods ...func(*Deps)) *env {
	t.Helper()
	auth.BcryptCost = bcrypt.MinCost
	f := fake.New(t, fakeOpts...)
	f.SetDefaultDir("/data/dl")
	network, address := f.Addr()
	client := rt.New(&scgi.Transport{Network: network, Address: address, Timeout: 300 * time.Millisecond})
	client.ProtectDefault("/data/dl")
	testFakeNetwork, testFakeAddress = network, address
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	clk := &testClock{t: time.Unix(1_700_000_000, 0)}
	store := state.New(client, d, clk.Now)
	client.SetLister(func() []clientpkg.Torrent { return store.Snapshot().Torrents })
	q := queue.New(queue.RealClock{})
	// A torrent a removal took out is stale in the list until the next poll.
	q.OnDone(MarkRemovedStale(store))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	svc := auth.New(d, clk.Now)
	e := &env{t: t, fake: f, client: client, db: d, store: store, queue: q, auth: svc, clock: clk}
	deps := Deps{
		Store: store, Queue: q, Client: client, DB: d, Auth: svc, Static: testStatic,
		Clock: clk.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		KeepAlive: time.Hour, DetailTimeout: 100 * time.Millisecond,
	}
	deps.Mover = mover.New(client, store, q, d, mover.WithClock(clk.Now), mover.WithPoll(2*time.Millisecond, 40))
	for _, m := range mods {
		m(&deps)
	}
	e.mover = deps.Mover
	e.srv = httptest.NewServer(New(deps))
	t.Cleanup(func() {
		e.srv.Close()
		cancel()
		<-done
		d.Close()
	})
	return e
}

type resp struct {
	status int
	header http.Header
	body   []byte
}

func (r *resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("body %q is not the JSON expected: %v", r.body, err)
	}
}

func (r *resp) errText(t *testing.T) string {
	t.Helper()
	var e struct{ Error string }
	r.json(t, &e)
	return e.Error
}

type reqOpt func(*http.Request)

func anon() reqOpt           { return func(r *http.Request) { r.Header.Del("Cookie") } }
func noCSRF() reqOpt         { return func(r *http.Request) { r.Header.Del("X-Agos") } }
func hdr(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }
func withCookie(c *http.Cookie) reqOpt {
	return func(r *http.Request) { r.Header.Del("Cookie"); r.AddCookie(c) }
}

// newRequest builds a request to the test server with the session cookie and
// the X-Agos header already set.
func (e *env) newRequest(method, path string, body any, opts ...reqOpt) *http.Request {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	r, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if method != "GET" && method != "HEAD" {
		r.Header.Set("X-Agos", "1")
	}
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (e *env) do(method, path string, body any, opts ...reqOpt) *resp {
	e.t.Helper()
	res, err := noRedirect.Do(e.newRequest(method, path, body, opts...))
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return &resp{status: res.StatusCode, header: res.Header, body: raw}
}

func sessionCookie(t *testing.T, r *resp) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == "agos_session" {
			return c
		}
	}
	return nil
}

// signIn runs setup and keeps the session cookie for later requests.
func (e *env) signIn() {
	e.t.Helper()
	r := e.do("POST", "/api/setup", map[string]string{"name": testName, "password": testPass}, anon())
	if r.status != 200 {
		e.t.Fatalf("setup: %d %s", r.status, r.body)
	}
	e.cookie = sessionCookie(e.t, r)
	if e.cookie == nil {
		e.t.Fatal("setup set no session cookie")
	}
}

// add puts a torrent in the fake and polls so the store has it.
func (e *env) add(ts ...fake.T) {
	e.t.Helper()
	for _, x := range ts {
		e.fake.Add(x)
	}
	e.store.Poll(context.Background())
}

func torrent(hash, name string) fake.T {
	return fake.T{
		Hash: hash, Name: name, Directory: "/data/dl", BasePath: "/data/dl/" + name,
		Size: 100, Done: 100, Complete: true, Active: true,
		Custom: map[string]string{"addtime": "1700000000"},
	}
}

// waitDone waits for the action and returns its final update.
func (e *env) waitDone(id string) queue.Update {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	u, err := e.queue.Wait(ctx, id)
	if err != nil {
		e.t.Fatalf("action %s: %v", id, err)
	}
	return u
}

// postAction posts to /api/actions and, when it is accepted, waits for every
// action it created.
func (e *env) postAction(body any) (*resp, []queue.Update) {
	e.t.Helper()
	r := e.do("POST", "/api/actions", body)
	if r.status != 202 {
		return r, nil
	}
	var out struct{ IDs []string }
	r.json(e.t, &out)
	var ups []queue.Update
	for _, id := range out.IDs {
		ups = append(ups, e.waitDone(id))
	}
	return r, ups
}

// sse reads server-sent events from a response body.
type sse struct {
	sc     *bufio.Scanner
	cancel context.CancelFunc
	res    *http.Response
}

type sseMsg struct {
	Event, Data, Comment string
}

func (e *env) events(opts ...reqOpt) *sse {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	req := e.newRequest("GET", "/api/events", nil, opts...).WithContext(ctx)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		e.t.Fatal(err)
	}
	s := &sse{sc: bufio.NewScanner(res.Body), cancel: cancel, res: res}
	e.t.Cleanup(func() { cancel(); res.Body.Close() })
	return s
}

// next returns the next event other than "attention", or a comment line.
func (s *sse) next(t *testing.T) sseMsg {
	t.Helper()
	for {
		if m := s.nextAny(t); m.Event != "attention" {
			return m
		}
	}
}

// nextAny returns the next event, or a comment line.
func (s *sse) nextAny(t *testing.T) sseMsg {
	t.Helper()
	var m sseMsg
	for s.sc.Scan() {
		line := s.sc.Text()
		switch {
		case line == "":
			if m.Event != "" || m.Comment != "" {
				return m
			}
		case strings.HasPrefix(line, ":"):
			m.Comment = strings.TrimSpace(line[1:])
			return m
		case strings.HasPrefix(line, "event: "):
			m.Event = line[len("event: "):]
		case strings.HasPrefix(line, "data: "):
			m.Data += line[len("data: "):]
		}
	}
	t.Fatalf("event stream ended: %v", s.sc.Err())
	return m
}

// ended reports whether the stream closes within a second.
func (s *sse) ended() bool {
	done := make(chan struct{})
	go func() {
		for s.sc.Scan() {
		}
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(time.Second):
		return false
	}
}

// e0 gives the address of the test's fake rtorrent while Deps are being built;
// newEnv stores it before the mods run.
func e0(d *Deps) (string, string) { return testFakeNetwork, testFakeAddress }

var testFakeNetwork, testFakeAddress string
