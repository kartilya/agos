package follow

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/feeds"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/release"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/state"
)

func makeTorrent(name string) ([]byte, string) {
	info := fmt.Sprintf("d6:lengthi5e4:name%d:%s12:piece lengthi16384e6:pieces40:%se", len(name), name, strings.Repeat("p", 40))
	sum := sha1.Sum([]byte(info))
	return []byte("d8:announce14:http://t.x/a/b4:info" + info + "e"), strings.ToUpper(hex.EncodeToString(sum[:]))
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	t      *testing.T
	fake   *fake.Server
	db     *db.DB
	add    *adder.Adder
	clk    *clock
	srv    *httptest.Server
	feedID int64
	showID int64

	mu       sync.Mutex
	files    map[string][]byte // path -> torrent
	status   map[string]int    // path -> forced status
	requests map[string]int
	posted   []string // RSS items, oldest first
	onFetch  func()   // called, without the lock, after each torrent is served
}

func newRig(t *testing.T) *rig {
	t.Helper()
	f := fake.New(t)
	f.SetDefaultDir("/data/dl")
	network, address := f.Addr()
	client := rt.New(&scgi.Transport{Network: network, Address: address, Timeout: 300 * time.Millisecond})
	client.ProtectDefault("/data/dl")
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := state.New(client, d, time.Now)
	q := queue.New(queue.RealClock{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	r := &rig{t: t, fake: f, db: d, clk: &clock{t: time.Unix(1_800_000_000, 0)},
		files: map[string][]byte{}, status: map[string]int{}, requests: map[string]int{}}
	r.add = adder.New(adder.Config{Client: client, Queue: q, DB: d, Store: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests[req.URL.Path]++
		if st := r.status[req.URL.Path]; st != 0 {
			http.Error(w, "no", st)
			return
		}
		w.Write(r.files[req.URL.Path])
		if fn := r.onFetch; fn != nil && strings.HasSuffix(req.URL.Path, ".torrent") {
			r.mu.Unlock()
			fn()
			r.mu.Lock()
		}
	}))
	t.Cleanup(func() { r.srv.Close(); cancel(); <-done; d.Close() })
	r.feedID, err = d.CreateFeed(db.Feed{Name: "Main", URL: r.srv.URL + "/SECRETKEY/rss", Label: "feedlabel", Enabled: true, Created: 1})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) engine() *Engine {
	return &Engine{DB: r.db, Add: r.add, Now: r.clk.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// follow stores a show named Severance with the given spec tweaks.
func (r *rig) follow(name string, mod func(*Show)) {
	s := Show{Match: Match{Mode: "starts", Words: strings.Fields(strings.ToLower(name))}, Copies: "best", Wait: 21600, From: "everything", Later: "ignore"}
	if mod != nil {
		mod(&s)
	}
	raw, _ := json.Marshal(s)
	id, err := r.db.CreateShow(db.ShowRow{Name: name, Spec: string(raw), Enabled: true, Created: 1})
	if err != nil {
		r.t.Fatal(err)
	}
	r.showID = id
}

// list stores a feed item seen now and serves its torrent. It returns the
// torrent's hash.
func (r *rig) list(title string) string {
	r.t.Helper()
	data, hash := makeTorrent(title)
	path := "/dl/SECRETKEY/" + title + ".torrent"
	r.mu.Lock()
	r.files[path] = data
	r.mu.Unlock()
	rel := release.Parse(title)
	_, err := r.db.AddFeedItems([]db.FeedItem{{FeedID: r.feedID, GUID: title, Title: title, Link: r.srv.URL + path,
		Seen: r.clk.Now().Unix(), Published: r.clk.Now().Unix(), Key: rel.Key, Episode: rel.Unit()}})
	if err != nil {
		r.t.Fatal(err)
	}
	return hash
}

func (r *rig) asks(title string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests["/dl/SECRETKEY/"+title+".torrent"]
}

func (r *rig) setStatus(title string, st int) {
	r.mu.Lock()
	r.status["/dl/SECRETKEY/"+title+".torrent"] = st
	r.mu.Unlock()
}

const (
	plain = "Severance.S03E06.2160p.WEB-DL.DDP5.1.H.265-GRP"
	hdr   = "Severance.S03E06.2160p.WEB-DL.DDP5.1.HDR.H.265-GRP"
	dv    = "Severance.S03E06.2160p.WEB-DL.DDP5.1.DV.HDR.H.265-GRP"
)

func TestThreeCopiesLoadOnlyTheDVOne(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Label = "shows" })
	e := r.engine()
	ctx := context.Background()
	r.list(plain)
	r.clk.Advance(5 * time.Minute)
	r.list(hdr)
	r.clk.Advance(5 * time.Minute)
	dvHash := r.list(dv)
	e.Tick(ctx)
	r.clk.Advance(6 * time.Hour)
	e.Tick(ctx)
	loads := r.fake.Loads()
	if len(loads) != 1 {
		t.Fatalf("loads = %d", len(loads))
	}
	got, ok := r.fake.Torrent(dvHash)
	if !ok || got.Custom["agos"] != "1" || got.Custom["1"] != "shows" {
		t.Fatalf("torrent = %+v %v", got, ok)
	}
	if acts, _ := r.db.ListActivity(0, 10, []string{"grabbed"}); len(acts) != 1 {
		t.Fatalf("activity = %+v", acts)
	}
}

func TestOneLoadOfTheBestCopyWhenTheWindowCloses(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Label = "shows"; s.Quality = []string{"1080p", "2160p"} })
	e := r.engine()
	ctx := context.Background()
	r.list(plain)
	r.clk.Advance(5 * time.Minute)
	hdrHash := r.list(hdr)
	if n := e.Tick(ctx); n != 0 {
		t.Fatalf("grabbed %d inside the window", n)
	}
	if len(r.fake.Loads()) != 0 {
		t.Fatal("loaded early")
	}
	r.clk.Advance(6 * time.Hour)
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d", n)
	}
	e.Tick(ctx)
	loads := r.fake.Loads()
	if len(loads) != 1 {
		t.Fatalf("loads = %d", len(loads))
	}
	got, ok := r.fake.Torrent(hdrHash)
	if !ok || got.Custom["agos"] != "1" || got.Custom["1"] != "shows" {
		t.Fatalf("torrent = %+v %v", got, ok)
	}
	acts, _ := r.db.ListActivity(0, 10, []string{"grabbed"})
	if len(acts) != 1 || acts[0].Name != hdr || !strings.HasPrefix(acts[0].Detail, "Severance · best of 2") {
		t.Fatalf("activity = %+v", acts)
	}
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].State != "grabbed" || gs[0].Hash != hdrHash || gs[0].Title != hdr || gs[0].ItemID == 0 || gs[0].Episode == "" {
		t.Fatalf("grabs = %+v", gs)
	}
	if r.asks(plain) != 0 {
		t.Error("fetched the lesser copy")
	}
}

func TestARestartInTheWindowClosesItAtTheSameTime(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Quality = []string{"1080p", "2160p"} })
	ctx := context.Background()
	r.list(plain)
	r.engine().Tick(ctx)
	r.clk.Advance(5*time.Hour + 55*time.Minute)
	r.list(hdr)
	e2 := r.engine() // a restart: same database, a new engine
	if n := e2.Tick(ctx); n != 0 {
		t.Fatalf("grabbed %d at 5 h 55 min", n)
	}
	r.clk.Advance(6 * time.Minute) // 6 h 1 min after the first copy
	if n := e2.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d after the window", n)
	}
	if n := len(r.fake.Loads()); n != 1 {
		t.Fatalf("loads = %d", n)
	}
}

func TestAnEpisodeInImportedHistoryIsNotGrabbed(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	r.list(plain)
	link := r.srv.URL + "/dl/SECRETKEY/" + plain + ".torrent"
	if _, err := r.db.AddImportedGrabs([]db.Grab{{Link: link, Hash: "AB" + strings.Repeat("0", 38), At: 5}}); err != nil {
		t.Fatal(err)
	}
	if n := r.engine().Tick(context.Background()); n != 0 {
		t.Fatalf("grabbed %d", n)
	}
	if r.asks(plain) != 0 || len(r.fake.Loads()) != 0 {
		t.Error("fetched or loaded")
	}
}

func TestATorrentRtorrentHoldsIsRecordedNotAdded(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	hash := r.list(plain)
	r.fake.Add(fake.T{Hash: hash, Name: plain, Active: true})
	e := r.engine()
	if n := e.Tick(context.Background()); n != 1 {
		t.Fatalf("grabbed %d", n)
	}
	if len(r.fake.Loads()) != 0 {
		t.Error("loaded")
	}
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].State != "grabbed" || gs[0].Reason != "Already in rtorrent" || gs[0].Hash != hash {
		t.Fatalf("grabs = %+v", gs)
	}
	if n := e.Tick(context.Background()); n != 0 {
		t.Errorf("grabbed again: %d", n)
	}
}

func TestAHashAlreadyInAGrabRowIsNotAddedTwice(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	hash := r.list(plain)
	if _, err := r.db.AddImportedGrabs([]db.Grab{{Link: "https://other.example/x", Hash: hash, At: 5}}); err != nil {
		t.Fatal(err)
	}
	r.engine().Tick(context.Background())
	if len(r.fake.Loads()) != 0 {
		t.Error("loaded")
	}
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].Reason != grabbedBefore {
		t.Fatalf("grabs = %+v", gs)
	}
}

func TestFourFailuresMakeAGrabFailedAndStopTrying(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	r.list(plain)
	r.setStatus(plain, 500)
	e := r.engine()
	ctx := context.Background()
	e.Tick(ctx) // 1st failure, retry in 1 min
	e.Tick(ctx) // too soon
	if r.asks(plain) != 1 {
		t.Fatalf("asked %d times before the back-off", r.asks(plain))
	}
	for i, wait := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute} {
		r.clk.Advance(wait - time.Second)
		e.Tick(ctx)
		if r.asks(plain) != i+1 {
			t.Fatalf("asked early at step %d", i)
		}
		r.clk.Advance(time.Second)
		e.Tick(ctx)
		if r.asks(plain) != i+2 {
			t.Fatalf("step %d: asked %d", i, r.asks(plain))
		}
	}
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].State != "failed" || gs[0].Tries != 4 || gs[0].Reason == "" {
		t.Fatalf("grabs = %+v", gs)
	}
	if strings.Contains(gs[0].Reason, "SECRETKEY") || strings.Contains(gs[0].Reason, r.srv.URL) {
		t.Errorf("reason holds the link: %q", gs[0].Reason)
	}
	r.clk.Advance(48 * time.Hour)
	e.Tick(ctx)
	if r.asks(plain) != 4 {
		t.Errorf("a fifth request: %d", r.asks(plain))
	}
	acts, _ := r.db.ListActivity(0, 10, []string{"grab_failed"})
	if len(acts) != 1 || acts[0].Name != plain {
		t.Fatalf("activity = %+v", acts)
	}
	// No other copy of that episode is taken while the failure stands.
	r.list(dv)
	e.Tick(ctx)
	if r.asks(dv) != 0 {
		t.Error("grabbed another copy of a failed episode")
	}
}

func TestADismissedGrabIsNeverTriedAgainAndAnotherCopyIsTaken(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	r.list(plain)
	r.setStatus(plain, 500)
	e := r.engine()
	ctx := context.Background()
	for _, wait := range []time.Duration{0, time.Minute, 5 * time.Minute, 15 * time.Minute} {
		r.clk.Advance(wait)
		e.Tick(ctx)
	}
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].State != "failed" {
		t.Fatalf("grabs = %+v", gs)
	}
	r.setStatus(plain, 0)
	if n := e.Tick(ctx); n != 0 {
		t.Fatalf("grabbed %d while failed", n)
	}
	asked := r.asks(plain)
	if err := r.db.DismissGrab(gs[0].ID); err != nil {
		t.Fatal(err)
	}
	// The link works again, and the dismissed copy is still left alone: a
	// card the user let go must not come back.
	r.clk.Advance(48 * time.Hour)
	if n := e.Tick(ctx); n != 0 || r.asks(plain) != asked {
		t.Fatalf("grabbed %d after dismissing, asked %d times (was %d)", n, r.asks(plain), asked)
	}
	if gs, _ := r.db.Grabs(r.showID); len(gs) != 1 || gs[0].State != "dismissed" {
		t.Fatalf("grabs after dismissing = %+v", gs)
	}
	// Another copy of that episode is free to be taken.
	r.list(dv)
	if n := e.Tick(ctx); n != 1 || r.asks(dv) != 1 {
		t.Fatalf("grabbed %d of the other copy, asked %d times", n, r.asks(dv))
	}
	if len(r.fake.Loads()) != 1 {
		t.Errorf("loads = %d", len(r.fake.Loads()))
	}
}

func TestAPausedShowDoesNothing(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	r.list(plain)
	if err := r.db.SetShowEnabled(r.showID, false); err != nil {
		t.Fatal(err)
	}
	if n := r.engine().Tick(context.Background()); n != 0 || r.asks(plain) != 0 {
		t.Fatalf("grabbed %d, asked %d", n, r.asks(plain))
	}
}

func TestTheShowLabelFallsBackToTheFeedLabel(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	hash := r.list(plain)
	r.engine().Tick(context.Background())
	got, ok := r.fake.Torrent(hash)
	if !ok || got.Custom["1"] != "feedlabel" {
		t.Fatalf("torrent = %+v %v", got, ok)
	}
	acts, _ := r.db.ListActivity(0, 10, []string{"added"})
	if len(acts) != 1 || acts[0].Detail != "Followed show: Severance" {
		t.Fatalf("activity = %+v", acts)
	}
}

func TestTheUsualBestIsWaitedFor(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", nil)
	now := r.clk.Now().Unix()
	if err := r.db.NoteSeriesBest(release.Parse(plain).Key, "severance|s03e01", "Severance", "2160p", "DV.HDR", now-86400); err != nil {
		t.Fatal(err)
	}
	e := r.engine()
	ctx := context.Background()
	r.list(plain)
	if n := e.Tick(ctx); n != 0 || len(r.fake.Loads()) != 0 {
		t.Fatalf("plain 2160p loaded (%d)", n)
	}
	r.clk.Advance(25 * time.Minute)
	dvHash := r.list(dv)
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d", n)
	}
	if _, ok := r.fake.Torrent(dvHash); !ok || len(r.fake.Loads()) != 1 {
		t.Fatalf("loads = %d", len(r.fake.Loads()))
	}
	acts, _ := r.db.ListActivity(0, 10, []string{"grabbed"})
	if len(acts) != 1 || !strings.Contains(acts[0].Detail, "the usual best copy") {
		t.Fatalf("activity = %+v", acts)
	}
}

func TestAnEmptyDatabaseTicksQuietly(t *testing.T) {
	r := newRig(t)
	if n := r.engine().Tick(context.Background()); n != 0 {
		t.Fatal(n)
	}
}

func TestRunTicksOnAKick(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	hash := r.list(plain)
	kick, ch := Kicker()
	kick()
	kick() // never blocks
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.engine().Run(ctx, ch); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := r.fake.Torrent(hash); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the kick did not tick")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestAFailedLoadIsReallyLoadedOnItsRetry(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	hash := r.list(plain)
	r.fake.Fail("load.raw_start", "rtorrent is restarting")
	e := r.engine()
	ctx := context.Background()
	if n := e.Tick(ctx); n != 0 {
		t.Fatalf("grabbed %d while loads fail", n)
	}
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].State != "retry" {
		t.Fatalf("grabs = %+v", gs)
	}
	r.fake.Unfail("load.raw_start")
	r.clk.Advance(time.Minute)
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d on the retry", n)
	}
	if _, ok := r.fake.Torrent(hash); !ok {
		t.Fatal("the retry did not load the torrent")
	}
	gs, _ = r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].State != "grabbed" || gs[0].Reason == alreadyIn {
		t.Fatalf("grabs = %+v", gs)
	}
}

func TestAnotherShowsFailedRowDoesNotCountAsHere(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	hash := r.list(plain)
	if _, err := r.db.AddGrab(db.Grab{ShowID: 999, Hash: hash, Link: "https://feed.example/x", State: "failed", At: 5}); err != nil {
		t.Fatal(err)
	}
	if n := r.engine().Tick(context.Background()); n != 1 {
		t.Fatalf("grabbed %d", n)
	}
	if _, ok := r.fake.Torrent(hash); !ok {
		t.Fatal("not loaded")
	}
}

func TestAHashGrabbedBeforeAndStillInRtorrentIsRecordedNotAdded(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	hash := r.list(plain)
	r.fake.Add(fake.T{Hash: hash, Name: plain, Active: true})
	if _, err := r.db.AddImportedGrabs([]db.Grab{{Link: "https://feed.example/x", Hash: hash, At: 5}}); err != nil {
		t.Fatal(err)
	}
	r.engine().Tick(context.Background())
	if len(r.fake.Loads()) != 0 {
		t.Error("loaded")
	}
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].Reason != alreadyIn {
		t.Fatalf("grabs = %+v", gs)
	}
}

// post lists title on the rig's feed (published at the rig's clock) and serves
// its torrent; poll then reads the feed the way production does.
func (r *rig) post(title string) string {
	r.t.Helper()
	data, hash := makeTorrent(title)
	path := "/dl/SECRETKEY/" + title + ".torrent"
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[path] = data
	r.posted = append(r.posted, fmt.Sprintf("<item><title>%s</title><guid>%s</guid><link>%s</link><pubDate>%s</pubDate></item>",
		title, title, r.srv.URL+path, r.clk.Now().UTC().Format(time.RFC1123Z)))
	body := `<?xml version="1.0"?><rss version="2.0"><channel><title>Main</title>`
	for i := len(r.posted) - 1; i >= 0; i-- { // newest first, as feeds list
		body += r.posted[i]
	}
	r.files["/SECRETKEY/rss"] = []byte(body + "</channel></rss>")
	return hash
}

func (r *rig) poll() {
	r.t.Helper()
	f, ok, err := r.db.GetFeed(r.feedID)
	if err != nil || !ok {
		r.t.Fatal(err)
	}
	p := &feeds.Poller{DB: r.db, Client: feeds.NewClient(), Now: r.clk.Now}
	if _, err := p.Check(context.Background(), f); err != nil {
		r.t.Fatal(err)
	}
}

func TestThinHistoryThroughThePollerWaitsForTheBestCopy(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", nil) // best, 6 h wait, everything
	e := r.engine()
	ctx := context.Background()
	r.post(plain)
	r.poll()
	if n := e.Tick(ctx); n != 0 {
		t.Fatalf("grabbed the first copy at once (%d)", n)
	}
	r.clk.Advance(5 * time.Minute)
	r.post(hdr)
	r.poll()
	if n := e.Tick(ctx); n != 0 {
		t.Fatalf("grabbed the HDR copy at once (%d)", n)
	}
	r.clk.Advance(5 * time.Minute)
	dvHash := r.post(dv)
	r.poll()
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d when the DV copy came", n)
	}
	r.clk.Advance(6 * time.Hour)
	e.Tick(ctx)
	if loads := r.fake.Loads(); len(loads) != 1 {
		t.Fatalf("loads = %d", len(loads))
	}
	if _, ok := r.fake.Torrent(dvHash); !ok {
		t.Fatal("the DV copy was not loaded")
	}
}

func TestThinHistoryWaitsThenTakesTheBestListed(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Quality = []string{"1080p"} })
	e := r.engine()
	ctx := context.Background()
	hash := r.post("Severance.S03E06.1080p.WEB-DL.DDP5.1.H.264-GRP")
	r.poll()
	if n := e.Tick(ctx); n != 0 {
		t.Fatalf("grabbed a plain 1080p copy at once (%d)", n)
	}
	r.clk.Advance(6*time.Hour + time.Minute)
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d when the window closed", n)
	}
	if _, ok := r.fake.Torrent(hash); !ok {
		t.Fatal("not loaded")
	}
}

func TestTheUsualBestIsLearnedFromOtherEpisodes(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", nil)
	e := r.engine()
	ctx := context.Background()
	r.post("Severance.S03E05.2160p.WEB-DL.DDP5.1.H.265-GRP")
	r.poll()
	r.clk.Advance(7 * time.Hour)
	e.Tick(ctx) // E05 is grabbed once its window closes
	r.clk.Advance(7 * 24 * time.Hour)
	hash := r.post(plain) // E06 in the form E05 came in
	r.poll()
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d: the usual 2160p copy should go at once", n)
	}
	if _, ok := r.fake.Torrent(hash); !ok {
		t.Fatal("not loaded")
	}
	acts, _ := r.db.ListActivity(0, 10, []string{"grabbed"})
	if len(acts) != 2 || !strings.Contains(acts[0].Detail, "the usual best copy (2160p)") {
		t.Fatalf("activity = %+v", acts)
	}
}

func TestANewFeedsBacklogIsNotNewForANextShow(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0; s.From = "next" })
	r.post("Severance.S03E04.2160p.WEB-DL.DDP5.1.DV.HDR.H.265-GRP") // listed a day before the show
	r.post("Severance.S03E05.2160p.WEB-DL.DDP5.1.DV.HDR.H.265-GRP")
	r.clk.Advance(24 * time.Hour)
	setSince(r, r.clk.Now().Unix())
	r.clk.Advance(time.Minute)
	r.poll() // the feed's first poll stores its backlog now
	e := r.engine()
	if n := e.Tick(context.Background()); n != 0 {
		t.Fatalf("grabbed %d of the backlog", n)
	}
	r.clk.Advance(time.Minute)
	hash := r.post(dv) // published after the show started
	r.poll()
	if n := e.Tick(context.Background()); n != 1 {
		t.Fatalf("grabbed %d new episodes", n)
	}
	if _, ok := r.fake.Torrent(hash); !ok || len(r.fake.Loads()) != 1 {
		t.Fatalf("loads = %d", len(r.fake.Loads()))
	}
}

func setSince(r *rig, since int64) {
	r.t.Helper()
	row, _, _ := r.db.GetShow(r.showID)
	var s Show
	json.Unmarshal([]byte(row.Spec), &s)
	s.Since = since
	raw, _ := json.Marshal(s)
	row.Spec = string(raw)
	if _, err := r.db.UpdateShow(row); err != nil {
		r.t.Fatal(err)
	}
}

func TestAnImportedCopyProtectsItsEpisodeFromABetterCopy(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	r.list(plain)
	r.list(dv)
	link := r.srv.URL + "/dl/SECRETKEY/" + plain + ".torrent"
	if _, err := r.db.AddImportedGrabs([]db.Grab{{Link: link, At: 5}}); err != nil {
		t.Fatal(err)
	}
	if n := r.engine().Tick(context.Background()); n != 0 {
		t.Fatalf("grabbed %d", n)
	}
	if r.asks(dv) != 0 || len(r.fake.Loads()) != 0 {
		t.Error("fetched or loaded a second copy")
	}
}

func TestAShowChangedDuringATickGrabsNoMore(t *testing.T) {
	for name, change := range map[string]func(r *rig){
		"paused":  func(r *rig) { r.db.SetShowEnabled(r.showID, false) },
		"deleted": func(r *rig) { r.db.DeleteShow(r.showID) },
		"edited":  func(r *rig) { setSince(r, 12345) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.follow("Severance", func(s *Show) { s.Wait = 0 })
			r.list("Severance.S03E05.2160p.WEB-DL.DDP5.1.H.265-GRP")
			r.list(plain)
			once := sync.Once{}
			r.onFetch = func() { once.Do(func() { change(r) }) }
			if n := r.engine().Tick(context.Background()); n != 1 {
				t.Fatalf("grabbed %d", n)
			}
			if n := len(r.fake.Loads()); n != 1 {
				t.Fatalf("loads = %d", n)
			}
			if r.asks(plain) != 0 {
				t.Error("fetched the second episode after the change")
			}
		})
	}
}

func TestWithEveryCopyAFailedCopyDoesNotBlockTheOthers(t *testing.T) {
	r := newRig(t)
	r.follow("Severance", func(s *Show) { s.Wait = 0; s.Copies = "every" })
	r.list(plain)
	r.setStatus(plain, 500)
	e := r.engine()
	ctx := context.Background()
	for _, wait := range []time.Duration{0, time.Minute, 5 * time.Minute, 15 * time.Minute} {
		r.clk.Advance(wait)
		e.Tick(ctx)
	}
	hash := r.list(dv)
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d", n)
	}
	if _, ok := r.fake.Torrent(hash); !ok {
		t.Fatal("the other copy was not loaded")
	}
}

func TestGrabReasonsNameTheClient(t *testing.T) {
	if alreadyInText("rtorrent") != "Already in rtorrent" ||
		grabbedBeforeText("rtorrent") != "Grabbed before, and since removed from rtorrent" ||
		cantReachText("rtorrent") != "Couldn't reach rtorrent" {
		t.Error("rtorrent's sentences changed")
	}
	if alreadyInText("qBittorrent") != "Already in qBittorrent" ||
		grabbedBeforeText("qBittorrent") != "Grabbed before, and since removed from qBittorrent" ||
		cantReachText("qBittorrent") != "Couldn't reach qBittorrent" {
		t.Error("the sentences do not take the name")
	}
}

// refusedClient is a client whose sign-in is refused: every call answers so at
// once, as the real one does, and nothing goes out.
type refusedClient struct {
	client.Client
	asked atomic.Int64
}

func (c *refusedClient) Name() string { return "qBittorrent" }
func (c *refusedClient) refusal() error {
	c.asked.Add(1)
	return fmt.Errorf("%w: %w: qBittorrent did not accept the user name and password", client.ErrSignInRefused, client.ErrUnavailable)
}
func (c *refusedClient) Present(context.Context, string) (bool, error) { return false, c.refusal() }
func (c *refusedClient) Held(context.Context, string) (bool, bool, error) {
	return false, false, c.refusal()
}

// givesUp is a queue clock that has always run out of patience: the first
// failed attempt of an action is its last.
type givesUp struct{ n atomic.Int64 }

func (g *givesUp) Now() time.Time {
	return time.Unix(1_800_000_000, 0).Add(time.Duration(g.n.Add(1)) * time.Hour)
}
func (g *givesUp) After(time.Duration) <-chan time.Time {
	c := make(chan time.Time, 1)
	c <- time.Time{}
	return c
}

func TestGrabDuringRefusalIsRetriedLater(t *testing.T) {
	r := newRig(t)
	network, address := r.fake.Addr()
	rc := &refusedClient{Client: rt.New(&scgi.Transport{Network: network, Address: address, Timeout: 300 * time.Millisecond})}
	q := queue.New(&givesUp{}, queue.WithClientName("qBittorrent"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	store := state.New(rc, r.db, r.clk.Now)
	r.add = adder.New(adder.Config{Client: rc, Queue: q, DB: r.db, Store: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})

	r.follow("Severance", func(s *Show) { s.Wait = 0 })
	r.list(plain)
	r.engine().Tick(context.Background())
	gs, _ := r.db.Grabs(r.showID)
	if len(gs) != 1 || gs[0].State != "retry" || gs[0].Tries != 1 {
		t.Fatalf("grabs = %+v; want one grab, retrying, after one try", gs)
	}
	if gs[0].Reason != "qBittorrent didn't answer" {
		t.Errorf("reason = %q", gs[0].Reason)
	}
	if rc.asked.Load() == 0 {
		t.Fatal("the client was never asked")
	}
}
