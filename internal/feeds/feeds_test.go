package feeds

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRSS(t *testing.T) {
	items, err := ParseXML(fixture(t, "rss.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 5 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].GUID != "https://feed.example/torrents/123" || !strings.Contains(items[0].Link, "/123/") {
		t.Errorf("item 0 = %+v", items[0])
	}
	if items[0].Published != time.Date(2026, 11, 26, 21, 58, 52, 0, time.UTC).Unix() {
		t.Errorf("published = %d", items[0].Published)
	}
	// The enclosure wins over the link; with no guid the link is the guid.
	if !strings.HasSuffix(items[3].Link, "/126/SECRETKEY/file.torrent") || items[3].GUID != items[3].Link {
		t.Errorf("item 3 = %+v", items[3])
	}
}

func TestParseAtom(t *testing.T) {
	items, err := ParseXML(fixture(t, "atom.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].GUID != "https://feed.example/torrents/200" || !strings.HasSuffix(items[0].Link, "/200/SECRETKEY/file.torrent") {
		t.Errorf("entry 0 = %+v", items[0])
	}
	if items[0].Published == 0 || items[1].Published == 0 {
		t.Errorf("published = %d, %d", items[0].Published, items[1].Published)
	}
	if items[1].GUID != items[1].Link {
		t.Errorf("entry 1 guid = %q", items[1].GUID)
	}
}

func TestParseNotAFeed(t *testing.T) {
	for _, body := range []string{"<html><body>Log in</body></html>", "", "not xml at all", "{}"} {
		if _, err := ParseXML([]byte(body)); err == nil {
			t.Errorf("%q parsed", body)
		}
	}
}

func TestMask(t *testing.T) {
	cases := map[string]string{
		"https://feed.example/rss?passkey=SECRETKEY": "https://feed.example/…",
		"http://feed.example:8080/a/b":               "http://feed.example:8080/…",
		"":                                           "",
		"ftp://feed.example/x":                       "",
		"not a url":                                  "",
		"https:///nohost":                            "",
	}
	for in, want := range cases {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

type env struct {
	db   *db.DB
	feed db.Feed
	p    *Poller
	log  *bytes.Buffer
	now  *time.Time
}

func setup(t *testing.T, h http.Handler) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	id, err := d.CreateFeed(db.Feed{Name: "Example", URL: srv.URL + "/SECRETKEY/rss", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f, _, _ := d.GetFeed(id)
	now := time.Date(2026, 11, 26, 22, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	return &env{db: d, feed: f, log: &buf, now: &now, p: &Poller{
		DB: d, Client: srv.Client(), Now: func() time.Time { return now },
		Log: slog.New(slog.NewTextHandler(&buf, nil)),
	}}
}

func TestCheckStoresItemsAndSeriesBest(t *testing.T) {
	body := fixture(t, "rss.xml")
	e := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	added, err := e.p.Check(context.Background(), e.feed)
	if err != nil || added != 5 {
		t.Fatalf("added %d, err %v", added, err)
	}
	items, _ := e.db.FeedItems(nil, 0)
	if len(items) != 5 {
		t.Fatalf("stored %d", len(items))
	}
	best, _ := e.db.SeriesBest(0)
	withEpisode := 0
	for _, it := range items {
		if it.Key == "" || it.Episode == "" {
			t.Errorf("no key or unit on %q", it.Title)
		}
		if release.IsEpisodeUnit(it.Episode) {
			withEpisode++
		}
		if it.Seen != e.now.Unix() {
			t.Errorf("seen = %d", it.Seen)
		}
	}
	if withEpisode != 4 {
		t.Errorf("%d items with an episode key, want 4", withEpisode)
	}
	for _, it := range items {
		if strings.HasPrefix(it.Title, "A Documentary") && it.Episode != "a documentary about bridges 2026|film" {
			t.Errorf("the film's unit = %q", it.Episode)
		}
	}
	if _, ok := best["a documentary about bridges 2026"]; ok {
		t.Error("a film taught a usual copy")
	}
	b, ok := best["still a family"]
	if !ok || b.Resolution != "2160p" || b.HDR != "DV.HDR" {
		t.Errorf("series best = %+v (all %v)", b, best)
	}
	if b := best["another show"]; b.Resolution != "720p" {
		t.Errorf("another show best = %+v", b)
	}
	f, _, _ := e.db.GetFeed(e.feed.ID)
	if f.Error != "" || f.OK != e.now.Unix() || f.Checked != e.now.Unix() {
		t.Errorf("feed = %+v", f)
	}
	added, err = e.p.Check(context.Background(), e.feed)
	if err != nil || added != 0 {
		t.Errorf("second check: added %d, err %v", added, err)
	}
}

func TestCheckHTMLBodyKeepsItemsAndRecovers(t *testing.T) {
	good := fixture(t, "rss.xml")
	html := true
	e := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if html {
			w.Write([]byte("<!DOCTYPE html><html><body>Please log in</body></html>"))
			return
		}
		w.Write(good)
	}))
	if _, err := e.p.Check(context.Background(), e.feed); err == nil {
		t.Fatal("html accepted")
	}
	f, _, _ := e.db.GetFeed(e.feed.ID)
	if f.Error != "That address isn't a feed. It may be a login page." || f.Checked == 0 || f.OK != 0 {
		t.Errorf("feed = %+v", f)
	}
	html = false
	if _, err := e.p.Check(context.Background(), e.feed); err != nil {
		t.Fatal(err)
	}
	*e.now = e.now.Add(time.Hour)
	html = true
	before, _ := e.db.FeedItems(nil, 0)
	e.p.Check(context.Background(), e.feed)
	after, _ := e.db.FeedItems(nil, 0)
	if len(before) != 5 || len(after) != 5 {
		t.Errorf("items %d then %d", len(before), len(after))
	}
	f, _, _ = e.db.GetFeed(e.feed.ID)
	if f.Error == "" || f.OK == 0 {
		t.Errorf("failure after success: %+v", f)
	}
	html = false
	e.p.Check(context.Background(), e.feed)
	f, _, _ = e.db.GetFeed(e.feed.ID)
	if f.Error != "" || f.OK != e.now.Unix() {
		t.Errorf("not recovered: %+v", f)
	}
}

func TestCheckErrorsNeverHoldTheAddress(t *testing.T) {
	status := 403
	e := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch status {
		case 200:
			w.Write(make([]byte, maxFeedBytes+10))
		default:
			w.WriteHeader(status)
		}
	}))
	check := func(want string) {
		t.Helper()
		_, err := e.p.Check(context.Background(), e.feed)
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
		f, _, _ := e.db.GetFeed(e.feed.ID)
		if f.Error != want {
			t.Errorf("stored %q", f.Error)
		}
		for _, s := range []string{err.Error(), f.Error, e.log.String()} {
			if strings.Contains(s, "SECRETKEY") || strings.Contains(s, "127.0.0.1") {
				t.Errorf("address leaked: %q", s)
			}
		}
	}
	check("The feed answered with an error (403).")
	status = 200
	check("The feed is too large.")

	// A server that is gone: the raw error holds the address.
	e2 := setup(t, http.NotFoundHandler())
	e2.p.Client = &http.Client{Timeout: time.Second}
	e2.feed.URL = "http://127.0.0.1:1/SECRETKEY/rss"
	_, err := e2.p.Check(context.Background(), e2.feed)
	if err == nil || err.Error() != "The feed didn't answer." {
		t.Errorf("err = %v", err)
	}
	if strings.Contains(e2.log.String(), "SECRETKEY") {
		t.Error("log has the address")
	}
}

func TestNewClientLimits(t *testing.T) {
	c := NewClient()
	if c.Timeout != 20*time.Second {
		t.Errorf("timeout = %v", c.Timeout)
	}
	// An https feed that redirects to ftp, and a loop of redirects, both stop.
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ftp" {
			http.Redirect(w, r, "ftp://feed.example/x", http.StatusFound)
			return
		}
		http.Redirect(w, r, srv.URL+"/loop", http.StatusFound)
	}))
	defer srv.Close()
	for _, p := range []string{"/ftp", "/loop"} {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		if res, err := c.Do(req); err == nil {
			res.Body.Close()
			t.Errorf("%s followed", p)
		}
	}
}

func TestRunChecksDueFeedsAndKicks(t *testing.T) {
	body := fixture(t, "rss.xml")
	e := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	kicked := make(chan struct{}, 4)
	e.p.Kick = func() { kicked <- struct{}{} }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.p.Run(ctx); close(done) }()
	select {
	case <-kicked:
	case <-time.After(3 * time.Second):
		t.Fatal("no kick")
	}
	cancel()
	<-done
	items, _ := e.db.FeedItems(nil, 0)
	if len(items) != 5 {
		t.Errorf("stored %d", len(items))
	}
}
