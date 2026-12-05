package db

import "testing"

func TestFeedRoundTripAndChecks(t *testing.T) {
	d := openTemp(t)
	if l, err := d.ListFeeds(); err != nil || l == nil || len(l) != 0 {
		t.Fatalf("empty list = %v, %v", l, err)
	}
	id, err := d.CreateFeed(Feed{Name: "Main", URL: "https://feed.example/rss", Label: "TV", Enabled: true, Created: 5})
	if err != nil {
		t.Fatal(err)
	}
	f, ok, err := d.GetFeed(id)
	if err != nil || !ok || f.Name != "Main" || f.Every != 300 || !f.Enabled || f.Created != 5 || f.Label != "TV" {
		t.Fatalf("get = %+v, %v, %v", f, ok, err)
	}
	if _, ok, _ := d.GetFeed(99); ok {
		t.Error("unknown feed found")
	}
	if err := d.NoteFeedChecked(id, 100, "The feed didn't answer."); err != nil {
		t.Fatal(err)
	}
	f, _, _ = d.GetFeed(id)
	if f.Checked != 100 || f.OK != 0 || f.Error != "The feed didn't answer." {
		t.Fatalf("after a failure: %+v", f)
	}
	if err := d.NoteFeedChecked(id, 200, ""); err != nil {
		t.Fatal(err)
	}
	f, _, _ = d.GetFeed(id)
	if f.Checked != 200 || f.OK != 200 || f.Error != "" {
		t.Fatalf("after success: %+v", f)
	}
	if err := d.NoteFeedChecked(id, 300, "boom"); err != nil {
		t.Fatal(err)
	}
	f, _, _ = d.GetFeed(id)
	if f.OK != 200 {
		t.Errorf("a failure cleared ok: %+v", f)
	}
	f.Name, f.URL, f.Every, f.Enabled = "Renamed", "https://feed.example/other", 60, false
	if ok, err := d.UpdateFeed(f); err != nil || !ok {
		t.Fatalf("update = %v, %v", ok, err)
	}
	g, _, _ := d.GetFeed(id)
	if g.Name != "Renamed" || g.URL != "https://feed.example/other" || g.Every != 60 || g.Enabled || g.Checked != 300 {
		t.Fatalf("after update: %+v", g)
	}
	if ok, _ := d.UpdateFeed(Feed{ID: 99}); ok {
		t.Error("updated a missing feed")
	}
}

func TestFeedItemsAreNotStoredTwice(t *testing.T) {
	d := openTemp(t)
	fid, _ := d.CreateFeed(Feed{Name: "A", URL: "https://feed.example/a", Enabled: true})
	other, _ := d.CreateFeed(Feed{Name: "B", URL: "https://feed.example/b", Enabled: true})
	it := FeedItem{FeedID: fid, GUID: "g1", Title: "t", Link: "l", Published: 1, Seen: 10, Key: "k", Episode: "k|s01e01"}
	n, err := d.AddFeedItems([]FeedItem{it})
	if err != nil || n != 1 {
		t.Fatalf("first add = %d, %v", n, err)
	}
	n, err = d.AddFeedItems([]FeedItem{it})
	if err != nil || n != 0 {
		t.Fatalf("second add = %d, %v", n, err)
	}
	// The same guid on another feed is another item.
	it.FeedID = other
	if n, _ := d.AddFeedItems([]FeedItem{it}); n != 1 {
		t.Errorf("same guid on another feed added %d", n)
	}
	items, err := d.FeedItems(nil, 0)
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %+v, %v", items, err)
	}
}

func TestFeedItemsFilterOrderAndPrune(t *testing.T) {
	d := openTemp(t)
	a, _ := d.CreateFeed(Feed{Name: "A", URL: "https://feed.example/a", Enabled: true})
	b, _ := d.CreateFeed(Feed{Name: "B", URL: "https://feed.example/b", Enabled: true})
	d.AddFeedItems([]FeedItem{
		{FeedID: a, GUID: "3", Seen: 30, Key: "k"},
		{FeedID: b, GUID: "1", Seen: 10, Key: "k"},
		{FeedID: a, GUID: "2", Seen: 20, Key: "k"},
	})
	all, _ := d.FeedItems(nil, 0)
	if len(all) != 3 || all[0].Seen != 10 || all[2].Seen != 30 {
		t.Fatalf("not oldest first: %+v", all)
	}
	onlyA, _ := d.FeedItems([]int64{a}, 0)
	if len(onlyA) != 2 {
		t.Errorf("feed filter: %+v", onlyA)
	}
	since, _ := d.FeedItems([]int64{a, b}, 20)
	if len(since) != 2 {
		t.Errorf("since filter: %+v", since)
	}
	empty, err := d.FeedItems([]int64{999}, 0)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("no match = %v, %v", empty, err)
	}
	n, err := d.PruneFeedItems(25)
	if err != nil || n != 2 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if left, _ := d.FeedItems(nil, 0); len(left) != 1 || left[0].GUID != "3" {
		t.Errorf("left: %+v", left)
	}
}

func TestDeletingAFeedDropsItsItems(t *testing.T) {
	d := openTemp(t)
	a, _ := d.CreateFeed(Feed{Name: "A", URL: "https://feed.example/a", Enabled: true})
	b, _ := d.CreateFeed(Feed{Name: "B", URL: "https://feed.example/b", Enabled: true})
	d.AddFeedItems([]FeedItem{{FeedID: a, GUID: "1", Seen: 1, Key: "k"}, {FeedID: b, GUID: "1", Seen: 1, Key: "k"}})
	if err := d.DeleteFeed(a); err != nil {
		t.Fatal(err)
	}
	items, _ := d.FeedItems(nil, 0)
	if len(items) != 1 || items[0].FeedID != b {
		t.Fatalf("items after delete: %+v", items)
	}
	if err := d.DeleteFeed(a); err != nil {
		t.Errorf("deleting a missing feed: %v", err)
	}
}

func TestFeedTitlesCountsPerShow(t *testing.T) {
	d := openTemp(t)
	a, _ := d.CreateFeed(Feed{Name: "A", URL: "https://feed.example/a", Enabled: true})
	b, _ := d.CreateFeed(Feed{Name: "B", URL: "https://feed.example/b", Enabled: true})
	d.AddFeedItems([]FeedItem{
		{FeedID: a, GUID: "1", Title: "The.Lowdown.2025.S02E08.720p.AMZN.WEB-DL-RAWR", Seen: 1, Key: "the lowdown 2025"},
		{FeedID: a, GUID: "2", Title: "The.Lowdown.2025.S02E08.1080p.AMZN.WEB-DL-RAWR", Seen: 2, Key: "the lowdown 2025"},
		{FeedID: b, GUID: "3", Title: "Paramedics.AU.S07E07.720p.WEB-DL-WH", Seen: 3, Key: "paramedics au"},
		{FeedID: b, GUID: "4", Title: "Site news", Seen: 4, Key: ""},
	})
	all, err := d.FeedTitles(nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("titles = %+v, %v", all, err)
	}
	if all[0].Key != "the lowdown 2025" || all[0].Count != 2 || all[0].Title != "The Lowdown (2025)" {
		t.Errorf("first = %+v", all[0])
	}
	if all[1].Key != "paramedics au" || all[1].Count != 1 || all[1].Title != "Paramedics (AU)" {
		t.Errorf("second = %+v", all[1])
	}
	onlyB, _ := d.FeedTitles([]int64{b})
	if len(onlyB) != 1 || onlyB[0].Key != "paramedics au" {
		t.Errorf("feed filter: %+v", onlyB)
	}
}

func TestSeriesBestKeepsTheHigher(t *testing.T) {
	d := openTemp(t)
	for _, c := range [][2]string{{"1080p", "SDR"}, {"2160p", "DV.HDR"}, {"2160p", "HDR"}, {"720p", "SDR"}} {
		if err := d.NoteSeriesBest("k", "", "Show", c[0], c[1], 100); err != nil {
			t.Fatal(err)
		}
	}
	best, err := d.SeriesBest(0)
	if err != nil {
		t.Fatal(err)
	}
	if b := best["k"]; b.Resolution != "2160p" || b.HDR != "DV.HDR" || b.Title != "Show" {
		t.Fatalf("best = %+v", b)
	}
}

func TestSeriesBestHDRAndResolutionOrder(t *testing.T) {
	d := openTemp(t)
	d.NoteSeriesBest("k", "", "S", "2160p", "SDR", 1)
	d.NoteSeriesBest("k", "", "S", "2160p", "DV", 2)
	d.NoteSeriesBest("k", "", "S", "2160p", "HDR", 3)
	if b, _ := d.SeriesBest(0); b["k"].HDR != "HDR" {
		t.Errorf("HDR beats DV: %+v", b["k"])
	}
	d.NoteSeriesBest("k", "", "S", "1080p", "DV.HDR", 4) // lower resolution never wins
	if b, _ := d.SeriesBest(0); b["k"].Resolution != "2160p" || b["k"].HDR != "HDR" {
		t.Errorf("a lower resolution won: %+v", b["k"])
	}
}

func TestSeriesBestRefreshesSeenAndExpires(t *testing.T) {
	d := openTemp(t)
	d.NoteSeriesBest("k", "", "S", "2160p", "HDR", 100)
	d.NoteSeriesBest("k", "", "S", "2160p", "HDR", 500) // equal: refreshes seen
	if b, _ := d.SeriesBest(400); b["k"].Seen != 500 {
		t.Errorf("seen not refreshed: %+v", b)
	}
	if b, _ := d.SeriesBest(600); len(b) != 0 {
		t.Errorf("old entry returned: %+v", b)
	}
	// A lesser copy replaces a best nobody has listed for over 400 days.
	late := int64(500 + bestWindow + 10)
	d.NoteSeriesBest("k", "", "S", "720p", "SDR", late)
	if b, _ := d.SeriesBest(0); b["k"].Resolution != "720p" || b["k"].Seen != late {
		t.Errorf("stale best kept: %+v", b["k"])
	}
}

func TestShowRoundTrip(t *testing.T) {
	d := openTemp(t)
	if l, err := d.ListShows(); err != nil || l == nil || len(l) != 0 {
		t.Fatalf("empty list = %v, %v", l, err)
	}
	id, err := d.CreateShow(followed("Severance", `{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	s, ok, err := d.GetShow(id)
	if err != nil || !ok || s.Name != "Severance" || s.Spec != `{"x":1}` || !s.Enabled || s.Created == 0 || s.Source != "" {
		t.Fatalf("get = %+v, %v, %v", s, ok, err)
	}
	if err := d.SetShowEnabled(id, false); err != nil {
		t.Fatal(err)
	}
	s, _, _ = d.GetShow(id)
	if s.Enabled {
		t.Error("still enabled")
	}
	s.Name, s.Spec, s.Enabled = "Severance 2", `{"y":2}`, true
	if ok, err := d.UpdateShow(s); err != nil || !ok {
		t.Fatalf("update = %v, %v", ok, err)
	}
	s, _, _ = d.GetShow(id)
	if s.Name != "Severance 2" || s.Spec != `{"y":2}` || !s.Enabled {
		t.Fatalf("after update: %+v", s)
	}
	if ok, _ := d.UpdateShow(ShowRow{ID: 99}); ok {
		t.Error("updated a missing show")
	}
	if err := d.DeleteShow(id); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.GetShow(id); ok {
		t.Error("show still there")
	}
}

func followed(name, spec string) ShowRow { return ShowRow{Name: name, Spec: spec, Enabled: true} }

func TestGrabsRoundTrip(t *testing.T) {
	d := openTemp(t)
	a, err := d.AddGrab(Grab{ShowID: 1, Episode: "k|s01e01", Link: "l1", Hash: "AB", At: 20, State: "retry", Tries: 1})
	if err != nil {
		t.Fatal(err)
	}
	d.AddGrab(Grab{ShowID: 1, Episode: "k|s01e02", Link: "l2", At: 10})
	d.AddGrab(Grab{ShowID: 2, Link: "l3", At: 30})
	l, err := d.Grabs(1)
	if err != nil || len(l) != 2 || l[0].Link != "l2" || l[1].ID != a {
		t.Fatalf("grabs(1) = %+v, %v", l, err)
	}
	if l[0].State != "grabbed" || l[0].Source != "agos" {
		t.Errorf("defaults: %+v", l[0])
	}
	if all, _ := d.AllGrabs(); len(all) != 3 {
		t.Errorf("all = %+v", all)
	}
	g := l[1]
	g.State, g.Tries, g.Reason = "failed", 4, "The torrent server answered 500."
	if err := d.UpdateGrab(g); err != nil {
		t.Fatal(err)
	}
	l, _ = d.Grabs(1)
	if l[1].State != "failed" || l[1].Tries != 4 || l[1].Reason == "" || l[1].Link != "l1" {
		t.Errorf("after update: %+v", l[1])
	}
	if empty, err := d.Grabs(99); err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("no grabs = %v, %v", empty, err)
	}
}

func TestImportedGrabsSkipKnownLinks(t *testing.T) {
	d := openTemp(t)
	d.AddGrab(Grab{ShowID: 1, Link: "https://feed.example/t/1", At: 1})
	n, err := d.AddImportedGrabs([]Grab{
		{Link: "https://feed.example/t/1", Hash: "AAAA", At: 5},
		{Link: "https://feed.example/t/2", Hash: "BBBB", At: 6},
		{Link: "https://feed.example/t/2", Hash: "BBBB", At: 7}, // twice in one batch
		{Link: "https://feed.example/t/3", Hash: "CCCC", At: 8},
	})
	if err != nil || n != 2 {
		t.Fatalf("import = %d, %v", n, err)
	}
	if n, _ := d.AddImportedGrabs([]Grab{{Link: "https://feed.example/t/3", At: 9}}); n != 0 {
		t.Errorf("second import added %d", n)
	}
	all, _ := d.AllGrabs()
	if len(all) != 3 {
		t.Fatalf("grabs = %+v", all)
	}
	for _, g := range all[1:] {
		if g.Source != "rutorrent" || g.State != "grabbed" {
			t.Errorf("imported grab = %+v", g)
		}
	}
	links, _ := d.KnownLinks([]string{"https://feed.example/t/1", "https://feed.example/t/9"})
	if !links["https://feed.example/t/1"] || links["https://feed.example/t/9"] {
		t.Errorf("KnownLinks = %v", links)
	}
	hashes, _ := d.KnownHashes([]string{"bbbb", "ZZZZ"})
	if !hashes["bbbb"] || hashes["ZZZZ"] {
		t.Errorf("KnownHashes = %v", hashes)
	}
	if m, err := d.KnownLinks(nil); err != nil || len(m) != 0 {
		t.Errorf("empty KnownLinks = %v, %v", m, err)
	}
}

func TestMigrationFiveIsApplied(t *testing.T) {
	d := openTemp(t)
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0005_shows.sql'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("0005 applied = %d, %v", n, err)
	}
}

func TestDismissGrabMarksOnlyAFailedRow(t *testing.T) {
	d := openTemp(t)
	a, _ := d.AddGrab(Grab{Link: "https://x.example/a", State: "failed", Reason: "Couldn't download the link"})
	b, _ := d.AddGrab(Grab{Link: "https://x.example/b", State: "grabbed"})
	for _, id := range []int64{a, b, 999} {
		if err := d.DismissGrab(id); err != nil {
			t.Fatal(err)
		}
	}
	if g, ok, _ := d.GetGrab(a); !ok || g.State != "dismissed" || g.Reason != "Couldn't download the link" {
		t.Errorf("failed row = %+v %v", g, ok)
	}
	if g, _, _ := d.GetGrab(b); g.State != "grabbed" {
		t.Errorf("grabbed row = %+v", g)
	}
	if gs, _ := d.FailedGrabs(); len(gs) != 0 {
		t.Errorf("still listed as failed: %+v", gs)
	}
}

func TestDeleteGrabRemovesOneRow(t *testing.T) {
	d := openTemp(t)
	a, _ := d.AddGrab(Grab{Link: "https://x.example/a", State: "failed"})
	b, _ := d.AddGrab(Grab{Link: "https://x.example/b"})
	if g, ok, err := d.GetGrab(a); err != nil || !ok || g.State != "failed" {
		t.Fatalf("get = %+v %v %v", g, ok, err)
	}
	if err := d.DeleteGrab(a); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteGrab(999); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.GetGrab(a); ok {
		t.Error("still there")
	}
	if _, ok, _ := d.GetGrab(b); !ok {
		t.Error("the other row went too")
	}
}

func TestSeriesBestKeepsTheBestOfTheOtherEpisodes(t *testing.T) {
	d := openTemp(t)
	get := func() SeriesBest { b, _ := d.SeriesBest(0); return b["k"] }
	d.NoteSeriesBest("k", "e1", "S", "1080p", "SDR", 1)
	if b := get(); b.Episode != "e1" || b.OtherResolution != "" {
		t.Fatalf("first = %+v", b)
	}
	d.NoteSeriesBest("k", "e2", "S", "2160p", "SDR", 2) // e2 raises it: e1's best is the other
	if b := get(); b.Resolution != "2160p" || b.Episode != "e2" || b.OtherResolution != "1080p" {
		t.Fatalf("raised = %+v", b)
	}
	d.NoteSeriesBest("k", "e2", "S", "2160p", "DV.HDR", 3) // e2 again: the other stays e1's
	if b := get(); b.HDR != "DV.HDR" || b.OtherResolution != "1080p" || b.OtherHDR != "SDR" {
		t.Fatalf("raised again = %+v", b)
	}
	d.NoteSeriesBest("k", "e3", "S", "2160p", "HDR", 4) // lesser, but the best of the others
	if b := get(); b.HDR != "DV.HDR" || b.OtherResolution != "2160p" || b.OtherHDR != "HDR" {
		t.Fatalf("lesser = %+v", b)
	}
	d.NoteSeriesBest("k", "e4", "S", "2160p", "DV.HDR", 5) // another episode reaches it
	if b := get(); b.Episode != "e2" || b.OtherHDR != "DV.HDR" || b.Seen != 5 {
		t.Fatalf("equal = %+v", b)
	}
}

func TestFailedGrabsListsOnlyFailures(t *testing.T) {
	d := openTemp(t)
	d.AddGrab(Grab{Title: "ok", At: 1, State: "grabbed"})
	d.AddGrab(Grab{Title: "bad", At: 2, State: "failed"})
	d.AddGrab(Grab{Title: "again", At: 3, State: "retry"})
	gs, err := d.FailedGrabs()
	if err != nil || len(gs) != 1 || gs[0].Title != "bad" {
		t.Fatalf("%+v %v", gs, err)
	}
}
