package api

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/state"
)

type snapshotMsg struct {
	Rev      int64            `json:"rev"`
	Torrents []map[string]any `json:"torrents"`
	RtOK     bool             `json:"rtOK"`
	Totals   map[string]any   `json:"totals"`
	Pending  []map[string]any `json:"pending"`
}

func TestEventsNeedASession(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	if r := e.do("GET", "/api/events", nil, anon()); r.status != 401 {
		t.Errorf("no cookie: %d", r.status)
	}
}

func TestEventsHeadersThenSnapshotThenPatch(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	s := e.events()
	for k, want := range map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-store",
		"X-Accel-Buffering": "no",
	} {
		if got := s.res.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}

	m := s.next(t)
	var snap snapshotMsg
	if m.Event != "snapshot" {
		t.Fatalf("first message is %q", m.Event)
	}
	mustJSON(t, m.Data, &snap)
	if len(snap.Torrents) != 1 || snap.Torrents[0]["hash"] != "H1" || !snap.RtOK || snap.Pending == nil || snap.Totals["count"] != float64(1) {
		t.Errorf("snapshot = %s", m.Data)
	}

	e.add(torrent("H2", "Other.S01"))
	m = s.next(t)
	var ev struct {
		Rev    int64            `json:"rev"`
		Upsert []map[string]any `json:"upsert"`
		Remove []string         `json:"remove"`
	}
	if m.Event != "patch" {
		t.Fatalf("second message is %q", m.Event)
	}
	mustJSON(t, m.Data, &ev)
	if ev.Rev <= snap.Rev || len(ev.Upsert) != 1 || ev.Upsert[0]["hash"] != "H2" {
		t.Errorf("patch = %s (snapshot rev %d)", m.Data, snap.Rev)
	}
	if !strings.Contains(m.Data, `"remove":[]`) {
		t.Errorf("an empty remove is not []: %s", m.Data)
	}

	e.fake.Remove("H1")
	e.store.Poll(context.Background())
	m = s.next(t)
	if !strings.Contains(m.Data, `"upsert":[]`) || !strings.Contains(m.Data, `"remove":["H1"]`) {
		t.Errorf("removal patch = %s", m.Data)
	}
}

func TestEventsCarryQueueUpdates(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	s := e.events()
	s.next(t) // snapshot
	e.postAction(map[string]any{"kind": "stop", "hashes": []string{"H1"}})
	var states []string
	for len(states) < 3 {
		m := s.next(t)
		if m.Event != "action" {
			continue
		}
		var u map[string]any
		mustJSON(t, m.Data, &u)
		if u["hash"] != "H1" || u["kind"] != "stop" || u["label"] != "Stop Show.S01" {
			t.Errorf("update = %s", m.Data)
		}
		states = append(states, u["state"].(string))
	}
	if strings.Join(states, ",") != "pending,running,done" {
		t.Errorf("states = %v", states)
	}
}

func TestEventsSnapshotListsPendingActions(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	e.fake.Stall(3 * time.Second)
	r := e.do("POST", "/api/actions", map[string]any{"kind": "stop", "hashes": []string{"H1"}})
	if r.status != 202 {
		t.Fatal(r.body)
	}
	var snap snapshotMsg
	mustJSON(t, e.events().next(t).Data, &snap)
	if len(snap.Pending) != 1 || snap.Pending[0]["label"] != "Stop Show.S01" {
		t.Errorf("pending = %v", snap.Pending)
	}
}

func TestEventsDuringAStallAnswerAtOnceWithTheLastList(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	e.fake.Stall(3 * time.Second)
	e.store.Poll(context.Background()) // fails after the transport's timeout
	start := time.Now()
	var snap snapshotMsg
	m := e.events().next(t)
	mustJSON(t, m.Data, &snap)
	if d := time.Since(start); d > 150*time.Millisecond {
		t.Errorf("events took %v during a stall", d)
	}
	if len(snap.Torrents) != 1 || snap.RtOK {
		t.Errorf("want the last list with rtOK false: %s", m.Data)
	}
}

func TestActionsDuringAStallReturnAtOnceAndStayPending(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"), torrent("H2", "Other.S01"))
	e.fake.Stall(3 * time.Second)
	start := time.Now()
	r := e.do("POST", "/api/actions", map[string]any{"kind": "stop", "hashes": []string{"H1", "H2"}})
	if d := time.Since(start); d > 150*time.Millisecond {
		t.Errorf("POST /api/actions took %v during a stall", d)
	}
	var out struct{ IDs []string }
	r.json(t, &out)
	if r.status != 202 || len(out.IDs) != 2 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	p := e.queue.Pending()
	if len(p) != 2 || p[0].ID != out.IDs[0] || p[1].ID != out.IDs[1] {
		t.Errorf("pending = %+v", p)
	}
	for _, u := range p {
		if u.State == queue.StateDone || u.State == queue.StateFailed {
			t.Errorf("action %s is %s", u.ID, u.State)
		}
	}
}

func TestEventsKeepAlive(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.KeepAlive = 20 * time.Millisecond })
	e.signIn()
	s := e.events()
	s.next(t)
	if m := s.next(t); m.Comment == "" {
		t.Errorf("want a comment line, got %+v", m)
	}
}

func TestEventsEndWhenTheClientGoes(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	s := e.events()
	s.next(t)
	s.cancel()
	// The subscriptions are released: publishing to a store with no
	// subscribers must not wedge, and a new stream still works.
	e.add(torrent("H1", "Show.S01"))
	var snap snapshotMsg
	mustJSON(t, e.events().next(t).Data, &snap)
	if len(snap.Torrents) != 1 {
		t.Errorf("snapshot = %+v", snap)
	}
}

// stream is driven by hand here so the ordering rules can be checked without
// racing a real poller.
type streamRun struct {
	rec    *syncRecorder
	evs    chan state.Event
	ups    chan queue.Update
	done   chan struct{}
	cancel context.CancelFunc
}

func runStream(t *testing.T, snap state.Snapshot) *streamRun {
	t.Helper()
	s := &server{deps: Deps{KeepAlive: time.Hour}}
	ctx, cancel := context.WithCancel(context.Background())
	r := &streamRun{rec: &syncRecorder{ResponseRecorder: httptest.NewRecorder()}, evs: make(chan state.Event, 8), ups: make(chan queue.Update, 8),
		done: make(chan struct{}), cancel: cancel}
	req := httptest.NewRequest("GET", "/api/events", nil).WithContext(ctx)
	go func() {
		s.stream(r.rec, req, snap, nil, r.evs, r.ups)
		close(r.done)
	}()
	t.Cleanup(cancel)
	return r
}

func (r *streamRun) waitEnd(t *testing.T) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(time.Second):
		t.Fatal("the stream did not end")
	}
}

func TestStreamDropsPatchesAtOrBeforeTheSnapshot(t *testing.T) {
	r := runStream(t, state.Snapshot{Rev: 5})
	r.evs <- state.Event{Rev: 4, Remove: []string{"OLD"}}
	r.evs <- state.Event{Rev: 5, Remove: []string{"SAME"}}
	r.evs <- state.Event{Rev: 6, Remove: []string{"NEW"}}
	waitFor(t, func() bool { return strings.Contains(r.rec.body(), "NEW") })
	body := r.rec.body()
	if strings.Contains(body, "OLD") || strings.Contains(body, "SAME") {
		t.Errorf("stale patches were sent:\n%s", body)
	}
	if strings.Count(body, "event: patch") != 1 {
		t.Errorf("body:\n%s", body)
	}
}

func TestStreamEndsWhenAChannelIsClosedByItsOwner(t *testing.T) {
	r := runStream(t, state.Snapshot{})
	close(r.evs)
	r.waitEnd(t)
	r = runStream(t, state.Snapshot{})
	close(r.ups)
	r.waitEnd(t)
}

func TestStreamEndsWithTheRequest(t *testing.T) {
	r := runStream(t, state.Snapshot{})
	r.cancel()
	r.waitEnd(t)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

// syncRecorder lets the test read the body while the stream writes it.
type syncRecorder struct {
	*httptest.ResponseRecorder
	mu sync.Mutex
}

func (s *syncRecorder) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ResponseRecorder.Write(b)
}

func (s *syncRecorder) body() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ResponseRecorder.Body.String()
}

func TestABatchOfAHundredKeepsTheFeedOpenAndDeliversEveryPendingUpdate(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	var hashes []string
	for i := 0; i < 100; i++ {
		h := fmt.Sprintf("H%03d", i)
		hashes = append(hashes, h)
		e.fake.Add(torrent(h, "T"+h))
	}
	e.store.Poll(context.Background())
	s := e.events()
	s.next(t) // snapshot
	if r := e.do("POST", "/api/actions", map[string]any{"kind": "recheck", "hashes": hashes}); r.status != 202 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	pending := map[string]bool{}
	for len(pending) < 100 {
		m := s.next(t) // fails the test if the stream has ended
		if m.Event != "action" {
			continue
		}
		var u struct{ ID, State string }
		mustJSON(t, m.Data, &u)
		if u.State == "pending" {
			pending[u.ID] = true
		}
	}
}

// openRaw opens the stream with the client's own say over compression: the
// default client asks for gzip and unpacks it without saying so.
func openRaw(t *testing.T, e *env, acceptEncoding string) *http.Response {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	req := e.newRequest("GET", "/api/events", nil).WithContext(ctx)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	res, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); res.Body.Close() })
	return res
}

func TestEventsAreCompressedWhenTheBrowserAsksAndPatchesAreNotHeldBack(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for i := 0; i < 50; i++ {
		e.add(torrent(fmt.Sprintf("H%02d", i), fmt.Sprintf("Show.S01E%02d", i)))
	}
	res := openRaw(t, e, "gzip, deflate, br")
	if res.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(res.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("headers = %v", res.Header)
	}
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	next := func(want string) {
		t.Helper()
		for sc.Scan() {
			if sc.Text() == "event: "+want {
				return
			}
		}
		t.Fatalf("no %q event: %v", want, sc.Err())
	}
	next("snapshot")
	start := time.Now()
	e.add(torrent("Hnew", "Later.S01"))
	next("patch") // arrives through the compressor while the stream stays open
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("the patch took %v", d)
	}
}

func TestEventsArePlainTextWithoutAcceptEncoding(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	for _, ae := range []string{"", "br", "gzip;q=0"} {
		res := openRaw(t, e, ae)
		if enc := res.Header.Get("Content-Encoding"); enc != "" {
			t.Errorf("Accept-Encoding %q got Content-Encoding %q", ae, enc)
		}
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		if !sc.Scan() || sc.Text() != "event: snapshot" {
			t.Errorf("Accept-Encoding %q: first line %q", ae, sc.Text())
		}
	}
}
