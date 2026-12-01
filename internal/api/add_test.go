package api

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
)

var bg = context.Background()

// makeTorrent builds a torrent file whose info dictionary carries padding
// bytes of piece data, and returns it with its upper-case info hash.
func makeTorrent(name string, padding int) ([]byte, string) {
	info := fmt.Sprintf("d6:lengthi5e4:name%d:%s12:piece lengthi16384e6:pieces%d:%se",
		len(name), name, padding, strings.Repeat("p", padding))
	sum := sha1.Sum([]byte(info))
	return []byte("d8:announce14:http://t.x/a/b4:info" + info + "e"), strings.ToUpper(hex.EncodeToString(sum[:]))
}

// makeTorrentNoTracker is makeTorrent without an announce key.
func makeTorrentNoTracker(name string, padding int) ([]byte, string) {
	data, hash := makeTorrent(name, padding)
	return []byte(strings.Replace(string(data), "8:announce14:http://t.x/a/b", "", 1)), hash
}

type part struct {
	field, filename string
	data            []byte
}

func file(name string, data []byte) part { return part{"files", name, data} }
func field(name, value string) part      { return part{name, "", []byte(value)} }

func multipartBody(t *testing.T, parts ...part) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		if p.filename == "" {
			if err := w.WriteField(p.field, string(p.data)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		fw, err := w.CreateFormFile(p.field, p.filename)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(p.data)
	}
	w.Close()
	return &buf, w.FormDataContentType()
}

type gotResult struct {
	Name, Hash, Outcome, Reason string
}

func (e *env) postAdd(parts ...part) (*resp, []gotResult) {
	e.t.Helper()
	body, ctype := multipartBody(e.t, parts...)
	r := e.do("POST", "/api/torrents", body.Bytes(), hdr("Content-Type", ctype))
	var out struct{ Results []gotResult }
	if r.status == 200 {
		r.json(e.t, &out)
	}
	return r, out.Results
}

// waitLoads waits until the fake has received n load calls.
func (e *env) waitLoads(n int) []fake.Load {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if l := e.fake.Loads(); len(l) >= n {
			return l
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("fake has %d loads, want %d", len(e.fake.Loads()), n)
	return nil
}

// slowClient gives the server an rtorrent client that waits long enough for a
// 3 MB request even when the race detector slows everything down.
func slowClient(d *Deps) {
	network, address := e0(d)
	d.Client = rt.New(&scgi.Transport{Network: network, Address: address, Timeout: 10 * time.Second})
}

func TestAddBatchOf300(t *testing.T) {
	e := newEnv(t, slowClient)
	e.signIn()
	dupData, dupHash := makeTorrent("Already Here", 20)
	e.add(torrent(dupHash, "Already Here"))
	bigData, bigHash := makeTorrent("Big One", 3<<20)

	var parts []part
	parts = append(parts, field("label", "movies"), field("start", "true"))
	want := make([]string, 0, 300)
	for i := 0; i < 300; i++ {
		switch i {
		case 10:
			parts = append(parts, file("a.zip", []byte("PK\x03\x04 not a torrent")))
			want = append(want, "failed")
		case 20:
			parts = append(parts, file("dup.torrent", dupData))
			want = append(want, "already_here")
		case 150:
			parts = append(parts, file("big.torrent", bigData))
			want = append(want, "added")
		default:
			data, _ := makeTorrent(fmt.Sprintf("Small %03d", i), 20)
			parts = append(parts, file(fmt.Sprintf("s%03d.torrent", i), data))
			want = append(want, "added")
		}
	}
	r, results := e.postAdd(parts...)
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if len(results) != 300 {
		t.Fatalf("%d results, want 300", len(results))
	}
	notTorrent := 0
	for i, res := range results {
		if res.Outcome != want[i] {
			t.Fatalf("result %d = %+v, want outcome %s", i, res, want[i])
		}
		if res.Reason == "Not a torrent file" {
			notTorrent++
		}
	}
	if notTorrent != 1 {
		t.Errorf("%d results say Not a torrent file, want 1", notTorrent)
	}
	if results[10].Name != "a.zip" || results[20].Hash != dupHash || results[150].Hash != bigHash || results[150].Name != "Big One" {
		t.Errorf("names or hashes wrong: %+v %+v %+v", results[10], results[20], results[150])
	}
	if results[0].Name != "Small 000" || results[1].Name != "Small 001" {
		t.Errorf("results out of order: %+v %+v", results[0], results[1])
	}

	e.waitLoads(298)
	time.Sleep(100 * time.Millisecond)
	loads := e.fake.Loads()
	if len(loads) != 298 {
		t.Fatalf("%d loads, want 298", len(loads))
	}
	for i, l := range loads {
		if !l.Raw || !l.Start {
			t.Fatalf("load %d = raw %v start %v", i, l.Raw, l.Start)
		}
		joined := strings.Join(l.Extras, "|")
		if !strings.Contains(joined, `d.custom1.set="movies"`) || !strings.Contains(joined, "d.custom.set=agos,1") {
			t.Fatalf("load %d extras %v", i, l.Extras)
		}
	}

	// The limit was raised once, before the big torrent loaded.
	raises, bigSeen := 0, false
	var raisedTo int64
	for _, c := range e.fake.CallLog() {
		switch c.Method {
		case "network.xmlrpc.size_limit.set":
			raises++
			raisedTo, _ = c.Args[1].(int64)
			if bigSeen {
				t.Error("limit raised after the big torrent")
			}
		case "load.raw_start":
			if len(c.Args) > 1 && len(c.Args[1].([]byte)) > 3<<20 {
				bigSeen = true
			}
		}
	}
	if raises != 1 {
		t.Errorf("%d limit changes, want 1", raises)
	}
	if raisedTo < adder.RequestSize(int64(len(bigData))) || e.fake.XMLLimit() < adder.RequestSize(int64(len(bigData))) {
		t.Errorf("limit raised to %v (fake now %d), want at least the encoded request", raisedTo, e.fake.XMLLimit())
	}
	for _, p := range e.queue.Pending() {
		if p.Kind != "add" {
			t.Errorf("queue entry %q is not an add", p.Kind)
		}
	}
	if !bigSeen {
		t.Error("big torrent never loaded")
	}

	for _, h := range []string{results[0].Hash, bigHash} {
		ok, err := e.db.WasAdded(h)
		if err != nil || !ok {
			t.Errorf("WasAdded(%s) = %v, %v", h, ok, err)
		}
	}
	if ok, _ := e.db.WasAdded(dupHash); ok {
		t.Error("a torrent that was already here was marked added")
	}
}

func TestAddRefusesATorrentOverTheCap(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	data, _ := makeTorrent("Huge", 128<<20)
	r, res := e.postAdd(file("huge.torrent", data))
	if r.status != 200 || len(res) != 1 || res[0].Outcome != "failed" || res[0].Reason != "Too large for rtorrent" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	time.Sleep(50 * time.Millisecond)
	if len(e.fake.Loads()) != 0 {
		t.Error("a load was sent")
	}
}

func TestAddLinks(t *testing.T) {
	data, hash := makeTorrent("From Link", 20)
	var cookies []string
	link := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c := r.Header.Get("Cookie"); c != "" {
			cookies = append(cookies, c)
		}
		switch r.URL.Path {
		case "/page":
			w.Write([]byte("<html>Please log in</html>"))
		case "/t.torrent":
			w.Write(data)
		case "/redir":
			http.Redirect(w, r, "/t.torrent", http.StatusFound)
		case "/ftp":
			http.Redirect(w, r, "ftp://example.com/x.torrent", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/big":
			w.Write(bytes.Repeat([]byte("x"), 33<<20))
		default:
			http.NotFound(w, r)
		}
	}))
	defer link.Close()
	host := strings.TrimPrefix(link.URL, "http://")
	secret := "passkey=SECRET123"

	e := newEnv(t)
	e.signIn()
	lines := []string{
		link.URL + "/page?" + secret,
		link.URL + "/t.torrent?" + secret,
		link.URL + "/missing?" + secret,
		link.URL + "/ftp?" + secret,
		link.URL + "/loop?" + secret,
		link.URL + "/big?" + secret,
		"ftp://example.com/a.torrent?" + secret,
		"",
		link.URL + "/redir?" + secret,
	}
	r, res := e.postAdd(field("links", strings.Join(lines, "\r\n")), field("label", ""), field("start", "false"))
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if len(res) != 8 {
		t.Fatalf("%d results: %+v", len(res), res)
	}
	if res[0].Outcome != "failed" || res[0].Reason != "Not a torrent file" || res[0].Name != host {
		t.Errorf("html link: %+v", res[0])
	}
	if res[1].Outcome != "added" || res[1].Name != "From Link" || res[1].Hash != hash {
		t.Errorf("torrent link: %+v", res[1])
	}
	for _, i := range []int{2, 3, 4} {
		if res[i].Outcome != "failed" || res[i].Reason != "Couldn't download the link" {
			t.Errorf("link %d: %+v", i, res[i])
		}
	}
	if res[5].Outcome != "failed" || res[5].Reason == "" {
		t.Errorf("big link: %+v", res[5])
	}
	if res[6].Outcome != "failed" {
		t.Errorf("ftp link: %+v", res[6])
	}
	// The same torrent again, through a redirect, is already in this request.
	if res[7].Outcome != "already_here" {
		t.Errorf("redirected duplicate: %+v", res[7])
	}
	if strings.Contains(string(r.body), "SECRET123") || strings.Contains(string(r.body), "/page") {
		t.Errorf("the response echoes a link: %s", r.body)
	}
	if len(cookies) != 0 {
		t.Errorf("link requests carried cookies: %v", cookies)
	}
	loads := e.waitLoads(1)
	if !loads[0].Raw || loads[0].Start {
		t.Errorf("load = %+v", loads[0])
	}
	acts, err := e.db.ListActivity(0, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range acts {
		if strings.Contains(a.Detail+a.Name, "SECRET123") || strings.Contains(a.Detail+a.Name, link.URL) {
			t.Errorf("activity holds the link: %+v", a)
		}
	}
}

func TestAddMagnet(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	hash := strings.Repeat("AB", 20)
	uri := "magnet:?xt=urn:btih:" + strings.ToLower(hash) + "&dn=Cool+Show&tr=http%3A%2F%2Ft.x%2F%3Fpasskey%3DSECRET"
	r, res := e.postAdd(field("links", uri+"\nmagnet:?dn=nohash"), field("label", "tv"))
	if r.status != 200 || len(res) != 2 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if res[0].Outcome != "added" || res[0].Hash != hash || res[0].Name != "Cool Show" {
		t.Errorf("magnet: %+v", res[0])
	}
	if res[1].Outcome != "failed" {
		t.Errorf("bad magnet: %+v", res[1])
	}
	if strings.Contains(string(r.body), "SECRET") {
		t.Errorf("response echoes the tracker passkey: %s", r.body)
	}
	loads := e.waitLoads(1)
	if loads[0].Raw || loads[0].URI != uri || !strings.Contains(strings.Join(loads[0].Extras, "|"), `d.custom1.set="tv"`) {
		t.Errorf("load = %+v", loads[0])
	}
}

func TestAddReturnsPromptlyWhileRtorrentStalls(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.fake.Stall(3 * time.Second)
	a, _ := makeTorrent("One", 20)
	b, _ := makeTorrent("Two", 20)
	start := time.Now()
	r, res := e.postAdd(file("1.torrent", a), file("2.torrent", b))
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v", took)
	}
	if r.status != 200 || len(res) != 2 || res[0].Outcome != "added" || res[1].Outcome != "added" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	var loads int
	for _, p := range e.queue.Pending() {
		if p.State != "pending" && p.State != "running" {
			t.Errorf("action state %s", p.State)
		}
		if p.Kind == "add" {
			loads++
		}
	}
	if loads != 2 {
		t.Errorf("%d pending add actions, want 2", loads)
	}
	if ok, _ := e.db.WasAdded(res[0].Hash); ok {
		t.Error("marked added before the load succeeded")
	}
}

func TestAddDuplicateWithinARequest(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	a, _ := makeTorrent("Same", 20)
	_, res := e.postAdd(file("1.torrent", a), file("2.torrent", a))
	if len(res) != 2 || res[0].Outcome != "added" || res[1].Outcome != "already_here" {
		t.Fatalf("%+v", res)
	}
	e.waitLoads(1)
	time.Sleep(100 * time.Millisecond)
	if n := len(e.fake.Loads()); n != 1 {
		t.Errorf("%d loads, want 1", n)
	}
}

func TestAddNeedsASessionAndAValidRequest(t *testing.T) {
	e := newEnv(t)
	a, _ := makeTorrent("X", 20)
	body, ctype := multipartBody(t, file("x.torrent", a))
	if r := e.do("POST", "/api/torrents", body.Bytes(), hdr("Content-Type", ctype), anon()); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
	e.signIn()
	if r := e.do("POST", "/api/torrents", `{"a":1}`, hdr("Content-Type", "application/json")); r.status != 400 {
		t.Errorf("not multipart: %d", r.status)
	}
	if r, _ := e.postAdd(field("label", "x")); r.status != 400 {
		t.Errorf("nothing to add: %d", r.status)
	}
	if r, _ := e.postAdd(file("x.torrent", a), field("label", "a,b")); r.status != 400 || r.errText(t) == "" {
		t.Errorf("bad label: %d %s", r.status, r.body)
	}
	if r, _ := e.postAdd(file("x.torrent", a), field("start", "maybe")); r.status != 400 {
		t.Errorf("bad start: %d", r.status)
	}
	if len(e.fake.Loads()) != 0 {
		t.Error("a refused request loaded something")
	}
}

func TestAddAFileNearTheDefaultLimit(t *testing.T) {
	// 450 KB of file is about 600 KB on the wire, over rtorrent's 512 KB.
	e := newEnv(t, slowClient)
	e.signIn()
	data, _ := makeTorrent("Near", 450*1024)
	_, res := e.postAdd(file("near.torrent", data))
	if len(res) != 1 || res[0].Outcome != "added" {
		t.Fatalf("%+v", res)
	}
	e.waitLoads(1)
}

func TestAddAfterRtorrentRestarts(t *testing.T) {
	e := newEnv(t, slowClient)
	e.signIn()
	a, _ := makeTorrent("First", 3<<20)
	e.postAdd(file("a.torrent", a))
	e.waitLoads(1)
	e.fake.ResetXMLLimit() // rtorrent restarted
	b, _ := makeTorrent("Second", 3<<20)
	e.postAdd(file("b.torrent", b))
	e.waitLoads(2)
}

// rtorrent's own limit is 16 MiB on 0.15.5 and 64 MiB on 0.16.28. Agos must
// not set it lower for a file that fits: ruTorrent shares it.
func TestAddNeverLowersTheLimit(t *testing.T) {
	e := newEnv(t, slowClient)
	e.signIn()
	e.fake.SetXMLLimit(64 << 20)
	a, _ := makeTorrent("First", 3<<20)
	e.postAdd(file("a.torrent", a))
	e.waitLoads(1)
	for _, c := range e.fake.Calls() {
		if c == "network.xmlrpc.size_limit.set" {
			t.Error("the limit was set though the file fits under it")
		}
	}
	if got := e.fake.XMLLimit(); got != 64<<20 {
		t.Errorf("the limit is now %d", got)
	}
}

func TestAFailedRaiseIsNotRemembered(t *testing.T) {
	e := newEnv(t, slowClient)
	e.signIn()
	e.fake.Fail("network.xmlrpc.size_limit.set", "no")
	a, _ := makeTorrent("First", 1<<20)
	_, res := e.postAdd(file("a.torrent", a))
	if len(res) != 1 || res[0].Outcome != "added" {
		t.Fatalf("%+v", res)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline) && len(e.queue.Pending()) > 0; time.Sleep(10 * time.Millisecond) {
	}
	// Let it recover: the next large file must try the raise again.
	e.fake.Unfail("network.xmlrpc.size_limit.set")
	b, _ := makeTorrent("Second", 1<<20)
	e.postAdd(file("b.torrent", b))
	e.waitLoads(1)
	sets := 0
	for _, c := range e.fake.Calls() {
		if c == "network.xmlrpc.size_limit.set" {
			sets++
		}
	}
	if sets < 2 {
		t.Errorf("%d raise attempts, want the second file to try again", sets)
	}
}

func TestARepeatedAddIsAlreadyHereAndLoadsOnce(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	data, _ := makeTorrent("Again", 4096)
	_, first := e.postAdd(file("a.torrent", data))
	if len(first) != 1 || first[0].Outcome != "added" {
		t.Fatalf("first: %+v", first)
	}
	e.waitLoads(1)
	e.settle()
	_, second := e.postAdd(file("a.torrent", data))
	if len(second) != 1 || second[0].Outcome != "already_here" {
		t.Fatalf("second: %+v", second)
	}
	e.settle()
	if n := len(e.fake.Loads()); n != 1 {
		t.Errorf("%d loads, want 1", n)
	}
}

func TestAFailedLoadCanBeRetried(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.fake.Fail("load.raw_start", "no")
	data, _ := makeTorrent("Retry", 4096)
	_, first := e.postAdd(file("a.torrent", data))
	if len(first) != 1 || first[0].Outcome != "added" {
		t.Fatalf("first: %+v", first)
	}
	e.settle()
	if c := countCalls(e.fake.Calls(), "load.raw_start"); c != 1 {
		t.Fatalf("%d load attempts, want 1", c)
	}
	e.fake.Unfail("load.raw_start")
	_, second := e.postAdd(file("a.torrent", data))
	if len(second) != 1 || second[0].Outcome != "added" {
		t.Fatalf("retry: %+v", second)
	}
	e.waitLoads(1) // the failed attempt was not recorded, so this is the first load
}

func countCalls(calls []string, name string) (n int) {
	for _, c := range calls {
		if c == name {
			n++
		}
	}
	return n
}

func TestErasingATorrentClearsTheMemory(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("OTHER", "Other")) // an emptied list looks like an outage to the poller
	data, _ := makeTorrent("Erased", 4096)
	_, first := e.postAdd(file("a.torrent", data))
	e.waitLoads(1)
	e.settle()
	hash := first[0].Hash
	e.store.Poll(context.Background())
	if _, here := e.store.Get(hash); !here {
		t.Fatal("torrent never reached the store")
	}
	r, ups := e.postAction(map[string]any{"kind": "remove", "hashes": []string{hash}})
	if r.status != 202 || len(ups) != 1 || ups[0].State != queue.StateDone {
		t.Fatalf("remove: %d %s %+v", r.status, r.body, ups)
	}
	e.store.Poll(context.Background())
	if _, here := e.store.Get(hash); here {
		_, inFake := e.fake.Torrent(hash)
		t.Fatalf("still in the store after remove (fake has it: %v)", inFake)
	}
	_, second := e.postAdd(file("a.torrent", data))
	if second[0].Outcome != "added" {
		t.Fatalf("after erase: %+v", second)
	}
	e.waitLoads(2)
}

func TestConcurrentAddsOfOneFileLoadItOnce(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	data, _ := makeTorrent("Race", 4096)
	const n = 8
	outcomes := make(chan string, n)
	for i := 0; i < n; i++ {
		go func() {
			_, r := e.postAdd(file("a.torrent", data))
			if len(r) != 1 {
				outcomes <- "?"
				return
			}
			outcomes <- r[0].Outcome
		}()
	}
	added := 0
	for i := 0; i < n; i++ {
		switch o := <-outcomes; o {
		case "added":
			added++
		case "already_here":
		default:
			t.Errorf("outcome %q", o)
		}
	}
	e.waitLoads(1)
	e.settle()
	if added != 1 || len(e.fake.Loads()) != 1 {
		t.Errorf("%d added, %d loads, want 1 and 1", added, len(e.fake.Loads()))
	}
}
