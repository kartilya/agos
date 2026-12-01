package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/rt/fake"
)

// PHP serialize helpers, enough to write the plugin's three files.
func phpS(s string) string { return fmt.Sprintf(`s:%d:"%s";`, len(s), s) }

type rtFeed struct {
	hash, label, url string
	enabled          bool
}

type rtFilter struct {
	name, pattern, feedHash, label, dir string
	enabled                             bool
}

type rtPast struct {
	link, hash string
	at         int64
}

func rtFiles(t *testing.T, feeds []rtFeed, filters []rtFilter, past []rtPast) string {
	t.Helper()
	dir := t.TempDir()
	cache := filepath.Join(dir, "rss", "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	on := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	var info strings.Builder
	fmt.Fprintf(&info, `O:12:"rRSSMetaList":2:{%s%s%sa:%d:{`, phpS("hash"), phpS("info"), phpS("lst"), len(feeds))
	for _, f := range feeds {
		fmt.Fprintf(&info, `%sa:4:{%s%s%si:0;%si:%s;%s%s}`, phpS(f.hash), phpS("label"), phpS(f.label), phpS("auto"), phpS("enabled"), on(f.enabled), phpS("url"), phpS(f.url))
	}
	info.WriteString(`}}`)

	var fl strings.Builder
	fmt.Fprintf(&fl, `O:14:"rRSSFilterList":2:{%s%s%sa:%d:{`, phpS("hash"), phpS("filters"), phpS("lst"), len(filters))
	for i, f := range filters {
		fmt.Fprintf(&fl, `i:%d;O:10:"rRSSFilter":9:{%s%s%s%s%s%s%s%s%s%s%s%s%s%s%s%s%s%s}`, i,
			phpS("name"), phpS(f.name), phpS("pattern"), phpS(f.pattern), phpS("exclude"), phpS(""),
			phpS("enabled"), phpS(on(f.enabled)), phpS("rssHash"), phpS(f.feedHash), phpS("directory"), phpS(f.dir),
			phpS("label"), phpS(f.label), phpS("titleCheck"), phpS("1"), phpS("descCheck"), phpS("0"))
	}
	fl.WriteString(`}}`)

	var h strings.Builder
	fmt.Fprintf(&h, `O:11:"rRSSHistory":2:{%s%s%sa:%d:{`, phpS("hash"), phpS("history"), phpS("lst"), len(past))
	for _, p := range past {
		fmt.Fprintf(&h, `%sa:3:{%s%s%si:%d;%si:0;}`, phpS(p.link), phpS("hash"), phpS(p.hash), phpS("time"), p.at, phpS("cnt"))
	}
	h.WriteString(`}}`)
	for name, body := range map[string]string{"info": info.String(), "filters": fl.String(), "history": h.String()} {
		if err := os.WriteFile(filepath.Join(cache, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const (
	feedA = "https://feed.example/SECRETKEY/rss"
	feedB = "https://other.example/SECRETKEY2/rss"
	hashA = "4237f1a6a27ba1d23ac85c136eb3c8e1"
	hashB = "0123456789abcdef0123456789abcdef"
	sevHs = "79bbd9502cb9c5cebba86c4117d456154d5a92c6"
)

func sampleRutorrent(t *testing.T) string {
	return rtFiles(t,
		[]rtFeed{{hashA, "Main feed", feedA, true}, {hashB, "Other feed", feedB, false}},
		[]rtFilter{
			{"Severance", `/^Severance.*(1080|2160)p.*$/i`, hashA, "TV", "", true},
			{"Severance", `/^Severance.*(1080|2160)p.*$/i`, hashA, "TV", "", false}, // same name: " (2)"
			{"Matlock (2024)", `/^Matlock.2024.*2160p.*$/i`, hashB, "Shows", "/mnt/own", true},
			{"No Feed", `/^Foo.*1080p.*$/i`, "", "bad,label", "", true},
			{"Lost Feed", `/^Bar.*1080p.*$/i`, "ffffffffffffffffffffffffffffffff", "", "", true},
			{"By Hand", `/Americas\.Culinary\.Cup\.S\d{2}E\d{2}\.(1080|2160)p/i`, hashA, "TV", "", true},
		},
		[]rtPast{
			{"https://feed.example/SECRETKEY/dl/1.torrent", sevHs, 1700000100},
			{"https://feed.example/SECRETKEY/dl/2.torrent", "", 1700000200},
			{"https://feed.example/SECRETKEY/dl/2.torrent", "", 1700000300}, // repeated link
		})
}

type importRead struct {
	Feeds []struct {
		Name  string
		URL   string
		Known bool
	}
	Shows []struct {
		Name               string
		Text               string
		Known              bool
		EnabledInRutorrent bool
		Note               string
	}
	ByHand  []struct{ Name, Pattern, Why string }
	History int
	Problem string
}

func (e *env) counts() map[string]int {
	e.t.Helper()
	feeds, _ := e.db.ListFeeds()
	shows, _ := e.db.ListShows()
	grabs, _ := e.db.AllGrabs()
	act, _ := e.db.ListActivity(0, 500, nil)
	return map[string]int{"feeds": len(feeds), "shows": len(shows), "grabs": len(grabs), "activity": len(act)}
}

func TestReadImportChangesNothing(t *testing.T) {
	e, _, logs := secretEnv(t)
	dir := sampleRutorrent(t)
	before := e.counts()
	r := e.do("POST", "/api/import/rutorrent/read", map[string]any{"path": dir})
	var got importRead
	r.json(t, &got)
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if after := e.counts(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("read changed the database: %v -> %v", before, after)
	}
	if len(got.Feeds) != 2 || got.Feeds[0].Name != "Main feed" || got.Feeds[0].URL != "https://feed.example/…" || got.Feeds[0].Known {
		t.Errorf("feeds: %+v", got.Feeds)
	}
	if len(got.Shows) != 5 || got.Shows[0].Name != "Severance" || got.Shows[1].Name != "Severance (2)" || !got.Shows[0].EnabledInRutorrent || got.Shows[1].EnabledInRutorrent {
		t.Fatalf("shows: %+v", got.Shows)
	}
	if got.Shows[0].Text != "Get the best 2160p or 1080p copy of each new Severance episode, waiting up to 6 hours for a better one." {
		t.Errorf("text: %q", got.Shows[0].Text)
	}
	for _, s := range got.Shows {
		wantNote := ""
		if s.Name == "Matlock (2024)" {
			wantNote = "ruTorrent saved this one to its own folder. Agos files it by label."
		}
		if s.Note != wantNote || s.Known {
			t.Errorf("%s: note %q known %v", s.Name, s.Note, s.Known)
		}
	}
	if len(got.ByHand) != 1 || got.ByHand[0].Name != "By Hand" || !strings.Contains(got.ByHand[0].Pattern, `S\d{2}`) || got.ByHand[0].Why == "" {
		t.Errorf("by hand: %+v", got.ByHand)
	}
	if got.History != 2 || got.Problem != "" {
		t.Errorf("history %d problem %q", got.History, got.Problem)
	}
	noSecret(t, logs, r)
	if strings.Contains(string(r.body), "SECRETKEY") {
		t.Error("a feed address leaked")
	}
}

func TestImportCreatesPausedShowsFeedsAndHistory(t *testing.T) {
	e, _, logs := secretEnv(t)
	dir := sampleRutorrent(t)
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	var counts map[string]int
	r.json(t, &counts)
	if r.status != 200 || fmt.Sprint(counts) != "map[byHand:1 feeds:2 history:2 historyEpisodes:0 shows:5 updated:0]" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	noSecret(t, logs, r)

	feeds, _ := e.db.ListFeeds()
	if len(feeds) != 2 || feeds[0].Name != "Main feed" || feeds[0].URL != feedA || feeds[0].Every != 300 || !feeds[0].Enabled || feeds[0].Label != "TV" ||
		feeds[1].Enabled || feeds[1].Label != "Shows" {
		t.Fatalf("feeds: %+v", feeds)
	}
	var list struct{ Shows []showBody }
	e.do("GET", "/api/shows", nil).json(t, &list)
	byName := map[string]showBody{}
	for _, s := range list.Shows {
		byName[s.Name] = s
		if s.Enabled || s.Source != "rutorrent" || s.Spec.Since != clockNow {
			t.Errorf("%s: %+v", s.Name, s)
		}
	}
	if len(byName) != 5 {
		t.Fatalf("shows: %d", len(list.Shows))
	}
	if sp := byName["Severance"].Spec; len(sp.Feeds) != 1 || sp.Feeds[0] != feeds[0].ID || sp.Label != "TV" {
		t.Errorf("Severance: %+v", sp)
	}
	if sp := byName["Matlock (2024)"].Spec; len(sp.Feeds) != 1 || sp.Feeds[0] != feeds[1].ID {
		t.Errorf("Matlock: %+v", sp)
	}
	if sp := byName["No Feed"].Spec; len(sp.Feeds) != 0 || sp.Label != "" {
		t.Errorf("no feed, bad label: %+v", sp) // follows every feed, label dropped
	}
	if sh := byName["Lost Feed"]; len(sh.Spec.Feeds) != 0 || sh.Problem != feedNotImportedProblem {
		t.Errorf("unknown feed hash: %+v", sh)
	}
	if sh := byName["No Feed"]; sh.Problem != "" {
		t.Errorf("a filter for every feed: %+v", sh)
	}
	e.do("POST", "/api/shows/enabled", map[string]any{"ids": []int64{byName["Lost Feed"].ID}, "enabled": true})
	if row, _, _ := e.db.GetShow(byName["Lost Feed"].ID); row.Enabled {
		t.Error("a show tied to a feed that did not come over was turned on in bulk")
	}
	if _, ok := byName["By Hand"]; ok {
		t.Error("a by-hand filter was created")
	}
	grabs, _ := e.db.AllGrabs()
	if len(grabs) != 2 {
		t.Fatalf("grabs: %+v", grabs)
	}
	for _, g := range grabs {
		if g.Source != "rutorrent" || g.State != "grabbed" || g.ShowID != 0 || g.Link == "" {
			t.Errorf("grab: %+v", g)
		}
	}
	if grabs[0].Hash != sevHs || grabs[0].At != 1700000100 {
		t.Errorf("first grab: %+v", grabs[0])
	}
	act := e.activity("imported")
	if len(act) != 1 || act[0].Name != "ruTorrent" || act[0].Detail != "5 shows, 2 feeds, 2 past grabs" {
		t.Errorf("activity: %+v", act)
	}
}

func TestASecondImportAddsNothing(t *testing.T) {
	e, _, _ := secretEnv(t)
	dir := sampleRutorrent(t)
	e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	before := e.counts()
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	var got map[string]int
	r.json(t, &got)
	if r.status != 200 || got["feeds"] != 0 || got["shows"] != 0 || got["history"] != 0 || got["byHand"] != 1 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if after := e.counts(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("second run changed the database: %v -> %v", before, after)
	}
	// And the read now calls everything known.
	var rd importRead
	e.do("POST", "/api/import/rutorrent/read", map[string]any{"path": dir}).json(t, &rd)
	for _, f := range rd.Feeds {
		if !f.Known {
			t.Errorf("feed %s not known", f.Name)
		}
	}
	for _, s := range rd.Shows {
		if !s.Known {
			t.Errorf("show %s not known", s.Name)
		}
	}
	if rd.History != 0 {
		t.Errorf("history %d", rd.History)
	}
}

func TestImportKeepsWhatIsAlreadyHere(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Mine", feedA)) // same address as ruTorrent's first feed
	r := e.do("POST", "/api/shows", map[string]any{"name": "SEVERANCE", "enabled": true, "spec": spec("severance", nil)})
	if r.status != 201 {
		t.Fatal(r.body)
	}
	dir := sampleRutorrent(t)
	var rd importRead
	e.do("POST", "/api/import/rutorrent/read", map[string]any{"path": dir}).json(t, &rd)
	if !rd.Feeds[0].Known || rd.Feeds[1].Known || !rd.Shows[0].Known || rd.Shows[1].Known {
		t.Fatalf("known: %+v %+v", rd.Feeds, rd.Shows)
	}
	var got map[string]int
	e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir}).json(t, &got)
	if got["feeds"] != 1 || got["shows"] != 4 {
		t.Fatalf("%v", got)
	}
	feeds, _ := e.db.ListFeeds()
	if len(feeds) != 2 || feeds[0].ID != fid || feeds[0].Name != "Mine" {
		t.Errorf("feeds: %+v", feeds)
	}
	var list struct{ Shows []showBody }
	e.do("GET", "/api/shows", nil).json(t, &list)
	for _, s := range list.Shows {
		if s.Name == "Severance (2)" && (len(s.Spec.Feeds) != 1 || s.Spec.Feeds[0] != fid) {
			t.Errorf("a show maps to the existing feed: %+v", s.Spec.Feeds)
		}
	}
}

func TestImportRefusals(t *testing.T) {
	e, _, logs := secretEnv(t)
	empty := t.TempDir()
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, []byte("x"), 0o644)
	broken := t.TempDir()
	os.MkdirAll(filepath.Join(broken, "rss", "cache"), 0o755)
	os.WriteFile(filepath.Join(broken, "rss", "cache", "info"), []byte("SECRETKEY not php"), 0o644)
	os.WriteFile(filepath.Join(broken, "rss", "cache", "filters"), []byte("SECRETKEY not php"), 0o644)
	locked := t.TempDir()
	os.MkdirAll(filepath.Join(locked, "rss", "cache"), 0o755)
	os.WriteFile(filepath.Join(locked, "rss", "cache", "info"), []byte("x"), 0o000)
	for _, route := range []string{"/api/import/rutorrent/read", "/api/import/rutorrent"} {
		for name, c := range map[string]struct{ path, want string }{
			"no such folder": {filepath.Join(empty, "nope"), noRutorrentFolder},
			"empty folder":   {empty, noRutorrentFolder},
			"a file":         {file, noRutorrentFolder},
			"corrupt":        {broken, badRutorrentFiles},
			"relative":       {"settings", needFullPath},
			"empty":          {"", needFullPath},
		} {
			r := e.do("POST", route, map[string]any{"path": c.path})
			if r.status != 422 || r.errText(t) != c.want {
				t.Errorf("%s %s: %d %s", route, name, r.status, r.body)
			}
			noSecret(t, logs, r)
		}
		if os.Getuid() != 0 {
			if r := e.do("POST", route, map[string]any{"path": locked}); r.status != 422 || r.errText(t) != noRutorrentAccess {
				t.Errorf("%s locked: %d %s", route, r.status, r.body)
			}
		}
	}
	if c := e.counts(); c["feeds"] != 0 || c["shows"] != 0 || c["grabs"] != 0 {
		t.Errorf("refusals stored something: %v", c)
	}
}

func TestImportOverTheFeedCapStoresNothing(t *testing.T) {
	e, _, _ := secretEnv(t)
	for i := 0; i < 19; i++ {
		e.db.CreateFeed(dbFeed(fmt.Sprintf("F%d", i), fmt.Sprintf("http://f%d.example/x", i)))
	}
	dir := sampleRutorrent(t) // two new feeds: 21 in all
	var rd importRead
	e.do("POST", "/api/import/rutorrent/read", map[string]any{"path": dir}).json(t, &rd)
	if rd.Problem != "Agos follows up to 20 feeds. It has 19 and this would add 2." {
		t.Errorf("problem: %q", rd.Problem)
	}
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	if r.status != 422 || r.errText(t) != rd.Problem {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if c := e.counts(); c["feeds"] != 19 || c["shows"] != 0 || c["grabs"] != 0 || c["activity"] != 0 {
		t.Errorf("stored: %v", c)
	}
}

func TestImportOverTheShowCapStoresNothing(t *testing.T) {
	e, _, _ := secretEnv(t)
	for i := 0; i < 498; i++ {
		e.db.CreateShow(db.ShowRow{Name: fmt.Sprintf("S%d", i), Spec: `{}`, Created: 1})
	}
	dir := sampleRutorrent(t) // five new shows
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	if r.status != 422 || r.errText(t) != "Agos follows up to 500 shows. It has 498 and this would add 5." {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if c := e.counts(); c["feeds"] != 0 || c["shows"] != 498 {
		t.Errorf("stored: %v", c)
	}
}

func TestImportNeedsSignInAndTheHeader(t *testing.T) {
	e, _, _ := secretEnv(t)
	for _, route := range []string{"/api/import/rutorrent/read", "/api/import/rutorrent"} {
		if r := e.do("POST", route, map[string]any{"path": "/x"}, anon()); r.status != 401 {
			t.Errorf("%s anon: %d", route, r.status)
		}
		if r := e.do("POST", route, map[string]any{"path": "/x"}, noCSRF()); r.status != 403 && r.status != 400 {
			t.Errorf("%s no header: %d", route, r.status)
		}
	}
}

func TestAnImportedLinkIsNotGrabbedEvenWithTheShowOn(t *testing.T) {
	e, _, _ := secretEnv(t)
	fs := newFeedServer(t, cpDV)
	dir := rtFiles(t,
		[]rtFeed{{hashA, "Main", fs.url(), true}},
		[]rtFilter{{"Severance", `/^Severance.*(1080|2160)p.*$/i`, hashA, "TV", "", true}},
		// The link the feed gives this item (see feedXML).
		[]rtPast{{fs.URL + "/SECRETKEY/dl/0.torrent", sevHs, 1700000100}})
	if r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	feeds, _ := e.db.ListFeeds()
	var fb feedBody
	r := e.do("POST", "/api/feeds/"+formatInt(feeds[0].ID)+"/check", nil)
	r.json(t, &fb)
	if r.status != 200 || fb.Items != 1 || fb.Error != "" {
		t.Fatalf("feed check: %d %s", r.status, r.body)
	}
	shows, _ := e.db.ListShows()
	if r := e.do("POST", "/api/shows/enabled", map[string]any{"ids": []int64{shows[0].ID}, "enabled": true}); r.status != 204 {
		t.Fatal(r.body)
	}
	e.clock.Advance(7 * 3600 * time.Second) // well past the wait
	eng := &follow.Engine{DB: e.db, Now: e.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Add: adder.New(adder.Config{Client: e.client, Queue: e.queue, DB: e.db, Store: e.store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})}
	if g := eng.Tick(context.Background()); g != 0 {
		t.Errorf("the engine grabbed %d", g)
	}
	// Nothing was even tried: the only grab row is the imported one.
	if grabs, _ := e.db.AllGrabs(); len(grabs) != 1 || grabs[0].Source != "rutorrent" {
		t.Errorf("grabs: %+v", grabs)
	}
	// Control: the same show, with nothing imported, would have taken it.
	e2, _, _ := secretEnv(t)
	fs2 := newFeedServer(t, cpDV)
	if r := e2.do("POST", "/api/feeds", map[string]any{"name": "Main", "url": fs2.url()}); r.status != 201 {
		t.Fatal(r.body)
	}
	e2.do("POST", "/api/shows", map[string]any{"name": "Severance", "enabled": true, "spec": spec("severance", nil)})
	e2.clock.Advance(7 * 3600 * time.Second)
	eng2 := &follow.Engine{DB: e2.db, Now: e2.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Add: adder.New(adder.Config{Client: e2.client, Queue: e2.queue, DB: e2.db, Store: e2.store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})}
	eng2.Tick(context.Background())
	if grabs, _ := e2.db.AllGrabs(); len(grabs) == 0 {
		t.Error("control: the engine should have tried the item")
	}
}

// A history hash still in rtorrent is stored with its episode, so another copy
// of that episode (here a better one, at another link) is not grabbed.
func TestAnImportedEpisodeStillInRtorrentBlocksItsOtherCopies(t *testing.T) {
	e, _, _ := secretEnv(t)
	e.fake.Add(fake.T{Hash: strings.ToUpper(sevHs), Name: "Severance.S03E06.1080p.WEB-DL.DDP5.1.H.264-GRP", Active: true})
	e.store.Poll(context.Background())
	fs := newFeedServer(t, cpDV)
	dir := rtFiles(t,
		[]rtFeed{{hashA, "Main", fs.url(), true}},
		[]rtFilter{{"Severance", `/^Severance.*(1080|2160)p.*$/i`, hashA, "TV", "", true}},
		[]rtPast{{"https://feed.example/SECRETKEY/old.torrent", sevHs, 1700000100}, {"https://feed.example/SECRETKEY/gone.torrent", hashB, 1700000200}})
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	var counts map[string]int
	r.json(t, &counts)
	if r.status != 200 || counts["history"] != 2 || counts["historyEpisodes"] != 1 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	grabs, _ := e.db.AllGrabs()
	if len(grabs) != 2 || grabs[0].Episode != "severance|s03e06" || grabs[1].Episode != "" {
		t.Fatalf("grabs: %+v", grabs)
	}
	feeds, _ := e.db.ListFeeds()
	e.do("POST", "/api/feeds/"+formatInt(feeds[0].ID)+"/check", nil)
	shows, _ := e.db.ListShows()
	sp := spec("severance", nil) // "Everything", so the date of the item plays no part
	e.do("PUT", "/api/shows/"+formatInt(shows[0].ID), map[string]any{"name": shows[0].Name, "enabled": true, "spec": sp})
	e.clock.Advance(7 * 3600 * time.Second)
	eng := &follow.Engine{DB: e.db, Now: e.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Add: adder.New(adder.Config{Client: e.client, Queue: e.queue, DB: e.db, Store: e.store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})}
	if g := eng.Tick(context.Background()); g != 0 {
		t.Errorf("the engine grabbed %d", g)
	}
	if n := len(e.fake.Loads()); n != 0 {
		t.Errorf("loads = %d", n)
	}
}

func TestImportBringsOverOnlyTheTickedShows(t *testing.T) {
	e, _, _ := secretEnv(t)
	dir := sampleRutorrent(t)
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir, "only": []string{"Severance (2)", "No Feed", "Not In The Plan"}})
	var counts map[string]int
	r.json(t, &counts)
	if r.status != 200 || counts["shows"] != 2 || counts["feeds"] != 2 || counts["history"] != 2 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	shows, _ := e.db.ListShows()
	if len(shows) != 2 || shows[0].Name != "Severance (2)" || shows[1].Name != "No Feed" {
		t.Fatalf("shows: %+v", shows)
	}
	act := e.activity("imported")
	if len(act) != 1 || act[0].Detail != "2 shows, 2 feeds, 2 past grabs" {
		t.Errorf("activity: %+v", act)
	}
}

func TestImportWithNoTickedShowsBringsFeedsAndHistory(t *testing.T) {
	e, _, _ := secretEnv(t)
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": sampleRutorrent(t), "only": []string{}})
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if c := e.counts(); c["feeds"] != 2 || c["shows"] != 0 || c["grabs"] != 2 {
		t.Errorf("stored: %v", c)
	}
}

func TestTheShowCapCountsOnlyTheTickedShows(t *testing.T) {
	e, _, _ := secretEnv(t)
	for i := 0; i < 498; i++ {
		e.db.CreateShow(db.ShowRow{Name: fmt.Sprintf("S%d", i), Spec: `{}`, Created: 1})
	}
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": sampleRutorrent(t), "only": []string{"Severance", "No Feed"}})
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if c := e.counts(); c["shows"] != 500 {
		t.Errorf("stored: %v", c)
	}
}
