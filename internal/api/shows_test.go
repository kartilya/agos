package api

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	cpPlain = "Severance.S03E06.2160p.WEB-DL.DDP5.1.H.265-GRP"
	cpHDR   = "Severance.S03E06.2160p.WEB-DL.DDP5.1.HDR.H.265-GRP"
	cpDV    = "Severance.S03E06.2160p.WEB-DL.DDP5.1.DV.HDR.H.265-GRP"
)

// feedXML lists the titles as an RSS feed. Links point at the secret path too.
func feedXML(host string, titles ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>`)
	for i, t := range titles {
		fmt.Fprintf(&b, `<item><title>%s</title><link>%s/SECRETKEY/dl/%d.torrent</link><guid>g%d</guid></item>`, t, host, i, i)
	}
	b.WriteString(`</channel></rss>`)
	return b.String()
}

type feedServer struct {
	*httptest.Server
	mu     sync.Mutex
	titles []string
	html   bool
}

func newFeedServer(t *testing.T, titles ...string) *feedServer {
	fs := &feedServer{titles: titles}
	fs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if r.URL.Path != "/SECRETKEY/rss" {
			http.NotFound(w, r)
			return
		}
		if fs.html {
			w.Write([]byte("<html><body>Please log in</body></html>"))
			return
		}
		w.Write([]byte(feedXML(fs.URL, fs.titles...)))
	}))
	t.Cleanup(fs.Close)
	return fs
}

func (f *feedServer) url() string { return f.URL + "/SECRETKEY/rss" }

// secretEnv is an env whose log is captured so tests can check nothing secret
// reaches it.
func secretEnv(t *testing.T) (*env, *bytes.Buffer, *syncBuf) {
	buf := &syncBuf{}
	e := newEnv(t, func(d *Deps) {
		d.Logger = slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	e.signIn()
	return e, nil, buf
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func noSecret(t *testing.T, logs *syncBuf, rs ...*resp) {
	t.Helper()
	for _, r := range rs {
		if bytes.Contains(r.body, []byte("SECRETKEY")) {
			t.Errorf("a response carries the secret: %s", r.body)
		}
	}
	if strings.Contains(logs.String(), "SECRETKEY") {
		t.Errorf("the log carries the secret: %s", logs.String())
	}
}

func TestFeedRoutes(t *testing.T) {
	e, _, logs := secretEnv(t)
	fs := newFeedServer(t, cpPlain, cpHDR)
	var rs []*resp
	r := e.do("POST", "/api/feeds", map[string]any{"name": "Main", "url": fs.url(), "label": "TV", "every": 300})
	rs = append(rs, r)
	var f feedBody
	r.json(t, &f)
	if r.status != 201 || f.ID == 0 || f.URL != fs.URL+"/…" || f.Items != 2 || f.OK == 0 || f.Error != "" || !f.Enabled || f.Label != "TV" {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	r = e.do("GET", "/api/feeds", nil)
	rs = append(rs, r)
	var list struct{ Feeds []feedBody }
	r.json(t, &list)
	if len(list.Feeds) != 1 || list.Feeds[0].Items != 2 {
		t.Fatalf("list: %s", r.body)
	}
	// Refusals.
	if r := e.do("POST", "/api/feeds", map[string]any{"name": "Main2", "url": fs.url(), "every": 300}); r.status != 409 || r.errText(t) != "That feed is already here." {
		t.Errorf("dup: %d %s", r.status, r.body)
	}
	for _, u := range []string{"ftp://x.example/a", "nonsense", "http:///x", ""} {
		if r := e.do("POST", "/api/feeds", map[string]any{"name": "X", "url": u, "every": 300}); r.status != 422 || r.errText(t) != "That isn't a web address." {
			t.Errorf("url %q: %d %s", u, r.status, r.body)
		}
	}
	if r := e.do("POST", "/api/feeds", map[string]any{"name": "", "url": fs.url() + "?a", "every": 300}); r.status != 400 {
		t.Errorf("empty name: %d", r.status)
	}
	if r := e.do("POST", "/api/feeds", map[string]any{"name": "X", "url": fs.url() + "?a", "every": 10}); r.status != 400 {
		t.Errorf("every: %d", r.status)
	}
	if r := e.do("POST", "/api/feeds", map[string]any{"name": "X", "url": fs.url() + "?a", "every": 300, "label": "a,b"}); r.status != 400 {
		t.Errorf("label: %d", r.status)
	}
	// A page that is not a feed is refused and not kept.
	fs.mu.Lock()
	fs.html = true
	fs.mu.Unlock()
	r = e.do("POST", "/api/feeds", map[string]any{"name": "Bad", "url": fs.url() + "?b", "every": 300})
	rs = append(rs, r)
	if r.status != 422 || r.errText(t) == "" {
		t.Errorf("html: %d %s", r.status, r.body)
	}
	r = e.do("GET", "/api/feeds", nil)
	r.json(t, &list)
	if len(list.Feeds) != 1 {
		t.Errorf("a failed feed was kept: %s", r.body)
	}
	// Check now, with the feed down: the feed comes back with its error.
	r = e.do("POST", "/api/feeds/"+formatInt(f.ID)+"/check", nil)
	rs = append(rs, r)
	var chk feedBody
	r.json(t, &chk)
	if r.status != 200 || chk.Error == "" || chk.Items != 2 {
		t.Errorf("check: %d %s", r.status, r.body)
	}
	fs.mu.Lock()
	fs.html = false
	fs.titles = append(fs.titles, cpDV)
	fs.mu.Unlock()
	r = e.do("POST", "/api/feeds/"+formatInt(f.ID)+"/check", nil)
	rs = append(rs, r)
	r.json(t, &chk)
	if chk.Error != "" || chk.Items != 3 {
		t.Errorf("check after: %s", r.body)
	}
	if r := e.do("POST", "/api/feeds/999/check", nil); r.status != 404 {
		t.Errorf("check unknown: %d", r.status)
	}
	// Update keeps the address when none is sent.
	r = e.do("PUT", "/api/feeds/"+formatInt(f.ID), map[string]any{"name": "Renamed", "label": "", "every": 600, "enabled": false})
	rs = append(rs, r)
	r.json(t, &f)
	if r.status != 200 || f.Name != "Renamed" || f.Enabled || f.Every != 600 || f.URL != fs.URL+"/…" {
		t.Fatalf("put: %d %s", r.status, r.body)
	}
	stored, _, _ := e.db.GetFeed(f.ID)
	if stored.URL != fs.url() {
		t.Errorf("address lost: %q", stored.URL)
	}
	// A new address replaces it (and a duplicate of another feed is refused).
	other := newFeedServer(t, cpPlain)
	r = e.do("PUT", "/api/feeds/"+formatInt(f.ID), map[string]any{"name": "Renamed", "every": 600, "enabled": true, "url": other.url()})
	rs = append(rs, r)
	if stored, _, _ = e.db.GetFeed(f.ID); r.status != 200 || stored.URL != other.url() {
		t.Errorf("replace: %d %s", r.status, r.body)
	}
	if r := e.do("PUT", "/api/feeds/999", map[string]any{"name": "x", "every": 600}); r.status != 404 {
		t.Errorf("put unknown: %d", r.status)
	}
	noSecret(t, logs, rs...)
}

func TestDeleteFeedPausesAShowLeftWithNoFeed(t *testing.T) {
	e, _, _ := secretEnv(t)
	a := e.db
	ida, _ := a.CreateFeed(dbFeed("A", "http://a.example/x"))
	idb, _ := a.CreateFeed(dbFeed("B", "http://b.example/x"))
	body := func(feeds ...int64) map[string]any {
		return map[string]any{"name": fmt.Sprint("S", len(feeds), feeds), "enabled": true,
			"spec": map[string]any{"match": map[string]any{"mode": "is", "words": []string{"x"}}, "feeds": feeds}}
	}
	var s1, s2, s3 showBody
	e.do("POST", "/api/shows", body(ida)).json(t, &s1)
	e.do("POST", "/api/shows", body(ida, idb)).json(t, &s2)
	e.do("POST", "/api/shows", body()).json(t, &s3) // every feed: untouched
	r := e.do("DELETE", "/api/feeds/"+formatInt(ida), nil)
	var out map[string]int
	r.json(t, &out)
	if r.status != 200 || fmt.Sprint(out) != "map[paused:1]" {
		t.Fatalf("delete: %d %s", r.status, r.body)
	}
	var list struct{ Shows []showBody }
	e.do("GET", "/api/shows", nil).json(t, &list)
	if len(list.Shows) != 3 {
		t.Fatalf("shows: %+v", list.Shows)
	}
	one, two, all := list.Shows[0], list.Shows[1], list.Shows[2]
	if one.Enabled || len(one.Spec.Feeds) != 0 || one.Problem != feedRemovedProblem {
		t.Errorf("left with no feed: %+v", one)
	}
	if !two.Enabled || len(two.Spec.Feeds) != 1 || two.Spec.Feeds[0] != idb || two.Problem != "" {
		t.Errorf("left with a feed: %+v", two)
	}
	if !all.Enabled || all.Problem != "" {
		t.Errorf("every feed: %+v", all)
	}
	// The bulk switch does not widen it; picking a feed does, and clears the problem.
	e.do("POST", "/api/shows/enabled", map[string]any{"ids": []int64{one.ID}, "enabled": true})
	e.do("GET", "/api/shows", nil).json(t, &list)
	if list.Shows[0].Enabled {
		t.Errorf("turned on with no feed: %+v", list.Shows[0])
	}
	put := body(idb)
	put["name"] = one.Name
	var after showBody
	e.do("PUT", "/api/shows/"+formatInt(one.ID), put).json(t, &after)
	if !after.Enabled || after.Problem != "" || len(after.Spec.Feeds) != 1 {
		t.Errorf("after picking a feed: %+v", after)
	}
	if r := e.do("DELETE", "/api/feeds/"+formatInt(ida), nil); r.status != 404 {
		t.Errorf("delete again: %d", r.status)
	}
}

func TestAtMostTwentyFeeds(t *testing.T) {
	e, _, _ := secretEnv(t)
	for i := 0; i < 20; i++ {
		e.db.CreateFeed(dbFeed(fmt.Sprint("F", i), fmt.Sprintf("http://h%d.example/x", i)))
	}
	fs := newFeedServer(t, cpPlain)
	if r := e.do("POST", "/api/feeds", map[string]any{"name": "21", "url": fs.url(), "every": 300}); r.status != 400 {
		t.Errorf("21st feed: %d %s", r.status, r.body)
	}
}
