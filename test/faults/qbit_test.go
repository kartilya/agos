package faults

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	qfake "getagos.app/agos/internal/qbit/fake"
	"getagos.app/agos/internal/torrentfile"
)

// The scenarios here run the real program against the fake qBittorrent. The
// fake sees what a real qBittorrent would: its counters (sign-in requests,
// calls) are what several of them judge.

const qbtAPI = "2.11.2"

func newQbitRig(t *testing.T, opts ...rigOption) *rig {
	t.Helper()
	return newRig(t, append([]rigOption{withQBittorrent(qbtAPI)}, opts...)...)
}

// seedQ puts a finished torrent in the fake and waits until Agos lists it.
func (r *rig) seedQ(n int, name, state, category string) string {
	r.t.Helper()
	h := hashN(n)
	r.qbt.Add(qfake.Torrent{Hash: h, Name: name, State: state, Category: category, SavePath: "/downloads",
		Size: 100, Progress: 1, Completed: 100, Downloaded: 100})
	r.obs.until(10*time.Second, "Agos lists "+name, func(v *view) bool { _, ok := v.torrents[h]; return ok })
	return h
}

// callsTo counts the requests the fake saw from index since on, whose path
// ends with api and whose "hashes" field names hash (any if hash is empty).
func callsTo(s *qfake.Server, since int, api, hash string) int {
	n := 0
	calls := s.Calls()
	if since > len(calls) {
		since = len(calls)
	}
	for _, c := range calls[since:] {
		if !strings.HasSuffix(c.Path, api) {
			continue
		}
		if hash != "" && !strings.Contains(strings.ToLower(c.Form.Get("hashes")), strings.ToLower(hash)) {
			continue
		}
		n++
	}
	return n
}

// Nothing answers for 30 seconds, then qBittorrent is back. The list stays
// on screen, the banner goes down and up, and what was asked meanwhile waits
// and is applied exactly once. The 30 seconds are real time: no scaling.
func TestQbitNoAnswerForThirtySecondsThenBack(t *testing.T) {
	t.Parallel()
	r := newQbitRig(t)
	t1 := r.seedQ(1, "One", "stoppedUP", "")
	t2 := r.seedQ(2, "Two", "uploading", "")

	out := time.Now()
	r.qbt.Slow(30 * time.Second) // every call outlives Agos's 1 s limit
	r.obs.until(10*time.Second, "the banner (qBittorrent not answering)", func(v *view) bool { return !v.rtOK })
	if v := r.obs.snapshot(); v.reason != "" || len(v.torrents) != 2 {
		t.Errorf("an outage should keep the list and name no reason: reason=%q torrents=%d", v.reason, len(v.torrents))
	}

	start := time.Now()
	ids := append(r.act("start", []string{t1}, nil), r.act("stop", []string{t2}, nil)...)
	if d := time.Since(start); d > time.Second {
		t.Errorf("two requests took %v during the outage; a click must never wait on qBittorrent", d)
	}
	r.obs.until(3*time.Second, "both actions shown as waiting", func(v *view) bool { return v.pending == 2 })

	time.Sleep(time.Until(out.Add(30 * time.Second)))
	if v := r.obs.snapshot(); v.rtOK || len(v.torrents) != 2 || v.pending != 2 {
		t.Errorf("after 30 s down: up=%v torrents=%d pending=%d, want down, 2, 2", v.rtOK, len(v.torrents), v.pending)
	}
	since := len(r.qbt.Calls())
	r.qbt.Slow(0)
	r.mustAllDone(r.finished(40*time.Second, ids...))
	r.obs.until(10*time.Second, "the banner gone", func(v *view) bool { return v.rtOK && v.sawDown >= 1 && v.sawUp >= 1 })

	if x, _ := r.qbt.Torrent(t1); x.State != "downloading" {
		t.Errorf("One should be started, state %q", x.State)
	}
	if x, _ := r.qbt.Torrent(t2); x.State != "stoppedDL" {
		t.Errorf("Two should be stopped, state %q", x.State)
	}
	// Calls made while nothing answered never applied; after it, each ran once.
	if n := callsTo(r.qbt, since, "torrents/start", t1); n != 1 {
		t.Errorf("start sent %d times after the outage, want 1", n)
	}
	if n := callsTo(r.qbt, since, "torrents/stop", t2); n != 1 {
		t.Errorf("stop sent %d times after the outage, want 1", n)
	}
	if n := count(r.activity("", "rtorrent_down"), "rtorrent_down"); n != 1 {
		t.Errorf("down recorded %d times, want 1", n)
	}
	if n := count(r.activity("", "rtorrent_up"), "rtorrent_up"); n != 1 {
		t.Errorf("up recorded %d times, want 1", n)
	}
}

// Answers that take a good part of the time limit are not an outage and fail
// nothing.
func TestQbitSlowAnswersAreNotAnOutage(t *testing.T) {
	t.Parallel()
	r := newQbitRig(t)
	t1 := r.seedQ(1, "One", "uploading", "")
	r.qbt.Slow(300 * time.Millisecond)
	ids := r.act("stop", []string{t1}, nil)
	r.mustAllDone(r.finished(20*time.Second, ids...))
	time.Sleep(1500 * time.Millisecond)
	if v := r.obs.snapshot(); !v.rtOK || v.sawDown != 0 {
		t.Errorf("slow answers were shown as an outage: up=%v down=%d", v.rtOK, v.sawDown)
	}
	if x, _ := r.qbt.Torrent(t1); x.State != "stoppedDL" {
		t.Errorf("not stopped: %q", x.State)
	}
	if n := count(r.activity("", "rtorrent_down"), "rtorrent_down"); n != 0 {
		t.Errorf("down recorded %d times for slow answers", n)
	}
}

// qBittorrent forgets the session (a restart does this): the next call is
// refused with 403, Agos signs in once and repeats the call. Nothing the
// person did fails, and the banner never shows.
func TestQbitForgottenSessionCostsOneSignIn(t *testing.T) {
	t.Parallel()
	r := newQbitRig(t)
	t1 := r.seedQ(1, "One", "uploading", "")
	t2 := r.seedQ(2, "Two", "stoppedUP", "")

	for round := 1; round <= 3; round++ {
		before := r.qbt.Logins()
		r.qbt.ExpireSession()
		hash, kind, want := t1, "stop", "stoppedDL"
		if round%2 == 0 {
			hash, kind, want = t2, "start", "downloading"
		}
		ids := r.act(kind, []string{hash}, nil)
		r.mustAllDone(r.finished(20*time.Second, ids...))
		time.Sleep(1200 * time.Millisecond) // polls go on meanwhile
		if n := r.qbt.Logins() - before; n != 1 {
			t.Errorf("round %d: %d sign-ins after the session was forgotten, want 1", round, n)
		}
		if x, _ := r.qbt.Torrent(hash); x.State != want {
			t.Errorf("round %d: %s state %q, want %q", round, kind, x.State, want)
		}
	}
	if v := r.obs.snapshot(); !v.rtOK || v.sawDown != 0 || len(v.torrents) != 2 {
		t.Errorf("a forgotten session showed: up=%v down=%d torrents=%d", v.rtOK, v.sawDown, len(v.torrents))
	}
}

// qBittorrent restarts: it goes quiet for a few seconds and comes back without
// the session. What was asked while it was away runs once, with one sign-in.
func TestQbitRestartThatForgetsTheSession(t *testing.T) {
	t.Parallel()
	r := newQbitRig(t)
	t1 := r.seedQ(1, "One", "stoppedUP", "")
	t2 := r.seedQ(2, "Two", "uploading", "")

	before := r.qbt.Logins()
	r.qbt.ExpireSession()
	r.qbt.Slow(5 * time.Second)
	r.obs.until(10*time.Second, "the banner", func(v *view) bool { return !v.rtOK })
	ids := append(r.act("start", []string{t1}, nil), r.act("stop", []string{t2}, nil)...)
	time.Sleep(2 * time.Second)
	since := len(r.qbt.Calls()) // calls so far were held, then dropped, and applied nothing
	r.qbt.Slow(0)
	r.mustAllDone(r.finished(40*time.Second, ids...))
	r.obs.until(10*time.Second, "the banner gone", func(v *view) bool { return v.rtOK && v.sawUp >= 1 })
	time.Sleep(1200 * time.Millisecond)

	if n := r.qbt.Logins() - before; n != 1 {
		t.Errorf("%d sign-ins for one restart, want 1", n)
	}
	if x, _ := r.qbt.Torrent(t1); x.State != "downloading" {
		t.Errorf("One not started: %q", x.State)
	}
	if x, _ := r.qbt.Torrent(t2); x.State != "stoppedDL" {
		t.Errorf("Two not stopped: %q", x.State)
	}
	// The first start after the restart meets the 403 that says the session is
	// gone; the repeat after the one sign-in is the one that applies. Never more.
	if n := callsTo(r.qbt, since, "torrents/start", t1); n < 1 || n > 2 {
		t.Errorf("start sent %d times after the restart, want 1 (or 2 with the refused one)", n)
	}
	if v := r.obs.snapshot(); len(v.torrents) != 2 {
		t.Errorf("the list lost torrents: %d", len(v.torrents))
	}
}

// A refused sign-in is tried once, never on a timer (qBittorrent bans an
// address after five wrong ones). Agos serves, says why, and asks again only
// when a person clicks Retry: one attempt each, and it recovers once the
// password is right.
func TestQbitRefusedSignInIsTriedOnceAndRetriedByHand(t *testing.T) {
	t.Parallel()
	const wrong = "wrong-pass-Zq81-not-the-real-one"
	r := newQbitRig(t, withPasswordGiven(wrong))
	// The rig already created the login, so Agos is up and serving.
	r.obs.until(15*time.Second, "the refused state", func(v *view) bool { return v.reason == "signin_refused" })
	if v := r.obs.snapshot(); v.rtOK {
		t.Error("a refused sign-in must show as not answering")
	}
	if n := r.qbt.Logins(); n != 1 {
		t.Fatalf("%d sign-in requests at start, want 1", n)
	}
	calls := len(r.qbt.Calls())

	// A minute with nobody clicking: no second sign-in, and no call of any kind.
	time.Sleep(60 * time.Second)
	if n := r.qbt.Logins(); n != 1 {
		t.Errorf("%d sign-in requests after a minute, want 1: a timer retried", n)
	}
	if n := len(r.qbt.Calls()); n != calls {
		t.Errorf("%d requests reached qBittorrent in a minute of refusal, want none", n-calls)
	}
	if v := r.obs.snapshot(); v.reason != "signin_refused" {
		t.Errorf("reason after a minute: %q", v.reason)
	}

	// Retry with the password still wrong: one attempt, a 409.
	resp, body := r.postRaw("/api/client/retry", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("retry while refused: %d %s, want 409", resp.StatusCode, body)
	}
	if n := r.qbt.Logins(); n != 2 {
		t.Errorf("%d sign-in requests after one Retry, want 2", n)
	}
	// Retry while qBittorrent does not answer: a 503, and still no ban risk
	// (the sign-in never reached it).
	r.qbt.Slow(30 * time.Second)
	resp, body = r.postRaw("/api/client/retry", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("retry with no answer: %d %s, want 503", resp.StatusCode, body)
	}
	r.qbt.Slow(0)
	if n := r.qbt.Logins(); n != 2 {
		t.Errorf("%d sign-in requests after the unanswered Retry, want 2", n)
	}

	// The person fixes the password in qBittorrent; Retry recovers.
	r.qbt.Add(qfake.Torrent{Hash: hashN(1), Name: "One", State: "uploading", Size: 100, Progress: 1, Completed: 100})
	r.qbt.SetLogin(qbtUser, wrong)
	resp, body = r.postRaw("/api/client/retry", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("retry with the right password: %d %s, want 204", resp.StatusCode, body)
	}
	r.obs.until(15*time.Second, "qBittorrent answering and listed", func(v *view) bool {
		_, ok := v.torrents[hashN(1)]
		return v.rtOK && v.reason == "" && ok
	})
	if n := r.qbt.Logins(); n != 3 {
		t.Errorf("%d sign-in requests after the fix, want 3", n)
	}

	// The password is in none of what Agos wrote, said or was started with.
	if b, _ := os.ReadFile(r.logf); strings.Contains(string(b), wrong) {
		t.Error("the password is in Agos's log")
	}
	for _, a := range r.cmd.Args {
		if strings.Contains(a, wrong) {
			t.Error("the password is on Agos's command line")
		}
	}
	for _, c := range r.qbt.Calls() {
		if strings.Contains(c.Path, wrong) {
			t.Error("the password is in a request address")
		}
	}
}

// A password in a file works as one in the environment does, and never shows.
func TestQbitPasswordFromAFile(t *testing.T) {
	t.Parallel()
	r := newQbitRig(t, withPasswordFile())
	t1 := r.seedQ(1, "One", "uploading", "")
	r.mustAllDone(r.finished(20*time.Second, r.act("stop", []string{t1}, nil)...))
	if n := r.qbt.Logins(); n != 1 {
		t.Errorf("%d sign-ins, want 1", n)
	}
	if b, _ := os.ReadFile(r.logf); strings.Contains(string(b), qbtDefault) {
		t.Error("the password is in Agos's log")
	}
	for _, a := range r.cmd.Args {
		if strings.Contains(a, qbtDefault) {
			t.Error("the password is on Agos's command line")
		}
	}
}

// --- a follow's grab during an outage ---

type feedServer struct {
	*httptest.Server
	mu    sync.Mutex
	items []string // titles, newest last
	files map[string][]byte
}

func (f *feedServer) add(title string, file []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, title)
	f.files[title] = file
}

func newFeedServer(t *testing.T) *feedServer {
	f := &feedServer{files: map[string][]byte{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.HasPrefix(req.URL.Path, "/t/") {
			w.Write(f.files[strings.TrimPrefix(req.URL.Path, "/t/")])
			return
		}
		var b strings.Builder
		b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>Test feed</title>`)
		now := time.Now().UTC()
		for i, title := range f.items {
			fmt.Fprintf(&b, `<item><title>%s</title><link>%s/t/%s</link><guid isPermaLink="false">item-%d</guid><pubDate>%s</pubDate></item>`,
				title, f.URL, title, i, now.Add(-time.Duration(len(f.items)-i)*time.Minute).Format(time.RFC1123Z))
		}
		b.WriteString(`</channel></rss>`)
		w.Header().Set("Content-Type", "application/rss+xml")
		w.Write([]byte(b.String()))
	}))
	t.Cleanup(f.Close)
	return f
}

// torrentFile makes a small torrent file with a made-up tracker.
func torrentFile(name string) []byte {
	info := fmt.Sprintf("d6:lengthi5e4:name%d:%s12:piece lengthi16384e6:pieces20:01234567890123456789e", len(name), name)
	return []byte("d8:announce31:http://tracker.invalid/announce4:info" + info + "e")
}

// A followed show's episode appears while qBittorrent is not answering. The
// grab waits for it and the torrent is added once afterwards, in the show's
// category. The outage is 15 s of real time.
func TestQbitFollowGrabDuringAnOutageIsAddedOnceInItsCategory(t *testing.T) {
	t.Parallel()
	r := newQbitRig(t)
	feed := newFeedServer(t)
	feed.add("Other.Show.S01E01.1080p.WEB.H264-GRP", torrentFile("Other.Show.S01E01.1080p.WEB.H264-GRP"))

	var f struct {
		ID int64 `json:"id"`
	}
	mustJSON(t, r.post("/api/feeds", map[string]any{"name": "Test feed", "url": feed.URL + "/rss", "every": 3600}, http.StatusCreated), &f)
	r.post("/api/shows", map[string]any{"name": "Test Show", "spec": map[string]any{
		"kind": "episodes", "match": map[string]any{"mode": "is", "words": []string{"test show"}},
		"copies": "first", "wait": 0, "from": "everything", "label": "TV Shows", "feeds": []int64{f.ID},
	}}, http.StatusCreated)

	out := time.Now()
	r.qbt.Slow(15 * time.Second)
	r.obs.until(10*time.Second, "the banner", func(v *view) bool { return !v.rtOK })
	title := "Test.Show.S01E01.1080p.WEB.H264-GRP"
	file := torrentFile(title)
	feed.add(title, file)
	resp, body := r.do("POST", fmt.Sprintf("/api/feeds/%d/check", f.ID), nil, "")
	if resp.StatusCode/100 != 2 {
		t.Fatalf("feed check: %d %s", resp.StatusCode, body)
	}
	time.Sleep(time.Until(out.Add(15 * time.Second)))
	if n := len(r.qbt.Torrents()); n != 0 {
		t.Fatalf("a torrent was added while nothing answered: %d", n)
	}
	since := len(r.qbt.Calls())
	r.qbt.Slow(0)

	hash := strings.ToUpper(infoHashOf(t, file))
	deadline := time.Now().Add(60 * time.Second)
	for {
		if x, ok := r.qbt.Torrent(hash); ok {
			if x.Category != "TV Shows" {
				t.Errorf("category %q, want TV Shows", x.Category)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the grabbed torrent never reached qBittorrent\n%s", r.obs.dump())
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.obs.until(10*time.Second, "the torrent listed", func(v *view) bool { _, ok := v.torrents[hash]; return ok && v.rtOK })
	// Check the feed again and let the follow run: nothing more is added.
	r.do("POST", fmt.Sprintf("/api/feeds/%d/check", f.ID), nil, "")
	time.Sleep(2 * time.Second)
	adds := 0
	for _, c := range r.qbt.Calls()[since:] {
		if strings.HasSuffix(c.Path, "torrents/add") {
			adds++
		}
	}
	if adds != 1 {
		t.Errorf("torrents/add sent %d times after the outage, want 1", adds)
	}
	if n := len(r.qbt.Torrents()); n != 1 {
		t.Errorf("%d torrents in qBittorrent, want 1", n)
	}
	if n := count(r.activity(hash, "added"), "added"); n != 1 {
		t.Errorf("added recorded %d times, want 1", n)
	}
	if n := count(r.activity(hash, "grabbed"), "grabbed"); n != 1 {
		t.Errorf("grabbed recorded %d times, want 1", n)
	}
}

func infoHashOf(t *testing.T, file []byte) string {
	h, _, err := torrentfile.InfoHash(file)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func mustJSON(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}
