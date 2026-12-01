package api

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/queue"
)

type stubDisks struct{ list []attention.Disk }

func (s stubDisks) Disks() []attention.Disk { return s.list }

type homeResp struct {
	Attention []attention.Item `json:"attention"`
	Disks     []struct {
		Path        string `json:"path"`
		State       string `json:"state"`
		UsedPercent int    `json:"usedPercent"`
		Total, Free int64
	} `json:"disks"`
	Today struct{ Added, Finished int } `json:"today"`
	Week  []struct {
		Day      string `json:"day"`
		Finished int    `json:"finished"`
		Bytes    int64  `json:"bytes"`
	} `json:"week"`
	Arriving []string `json:"arriving"`
}

func (e *env) home() homeResp {
	e.t.Helper()
	r := e.do("GET", "/api/home", nil)
	if r.status != 200 {
		e.t.Fatalf("home: %d %s", r.status, r.body)
	}
	var h homeResp
	r.json(e.t, &h)
	return h
}

func TestHomeNeedsASession(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, p := range []string{"/api/home", "/api/activity", "/api/settings"} {
		if r := e.do("GET", p, nil, anon()); r.status != 401 {
			t.Errorf("%s: %d", p, r.status)
		}
	}
	if r := e.do("PUT", "/api/settings", map[string]any{}, anon()); r.status != 401 {
		t.Errorf("PUT settings: %d", r.status)
	}
	if r := e.do("POST", "/api/password", map[string]any{}, anon()); r.status != 401 {
		t.Errorf("password: %d", r.status)
	}
}

func TestHomeShapeOnAnEmptyServer(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r := e.do("GET", "/api/home", nil)
	var raw map[string]json.RawMessage
	r.json(t, &raw)
	for _, k := range []string{"attention", "disks", "today", "week", "arriving"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("no %q in %s", k, r.body)
		}
	}
	for _, k := range []string{"attention", "disks", "arriving"} {
		if string(raw[k]) != "[]" {
			t.Errorf("%s = %s, want []", k, raw[k])
		}
	}
	if string(raw["today"]) != `{"added":0,"finished":0}` {
		t.Errorf("today = %s", raw["today"])
	}
	h := e.home()
	if len(h.Week) != 7 {
		t.Fatalf("week has %d days", len(h.Week))
	}
	for _, d := range h.Week {
		if d.Finished != 0 || d.Bytes != 0 {
			t.Errorf("empty server, day %+v", d)
		}
	}
}

func TestHomeCollectsWhatNeedsYouTheDisksAndWhatIsArriving(t *testing.T) {
	var disks stubDisks
	e := newEnv(t, func(d *Deps) { d.Disks = &disks })
	e.signIn()
	now := e.clock.Now().Unix()
	disks.list = []attention.Disk{{Path: "/data", Total: 1000, Free: 40, CheckedAt: now, LowSince: now - 30}}

	bad := torrent("E1", "broken.mkv")
	bad.Message = "Unregistered torrent"
	arriving := torrent("D1", "coming.mkv")
	arriving.Complete, arriving.Done = false, 10
	e.add(bad, arriving, torrent("OK", "fine.mkv"))
	if err := e.db.UpsertProblem(db.Problem{Kind: "move_failed", Hash: "M1", Name: "stuck.mkv", Reason: "The folder is full.", Since: now - 10}); err != nil {
		t.Fatal(err)
	}

	h := e.home()
	var got []string
	for _, i := range h.Attention {
		got = append(got, i.Kind)
	}
	if strings.Join(got, ",") != "disk_low,move_failed,torrent_error" {
		t.Errorf("attention kinds = %v: %+v", got, h.Attention)
	}
	if len(h.Disks) != 1 || h.Disks[0].Path != "/data" || h.Disks[0].State != "low" || h.Disks[0].UsedPercent != 96 {
		t.Errorf("disks = %+v", h.Disks)
	}
	if len(h.Arriving) != 1 || h.Arriving[0] != "D1" {
		t.Errorf("arriving = %v", h.Arriving)
	}
}

func TestHomeReportsAStaleDiskReadingAsUnknownWithoutAnAlarm(t *testing.T) {
	var disks stubDisks
	e := newEnv(t, func(d *Deps) { d.Disks = &disks })
	e.signIn()
	disks.list = []attention.Disk{{Path: "/data", Total: 1000, Free: 1, CheckedAt: e.clock.Now().Unix() - 600}}
	h := e.home()
	if len(h.Disks) != 1 || h.Disks[0].State != "unknown" || len(h.Attention) != 0 {
		t.Errorf("disks %+v attention %+v", h.Disks, h.Attention)
	}
}

func TestHomeDoesNotWaitOnRtorrent(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "a"))
	e.fake.Stall(3 * time.Second)
	start := time.Now()
	e.home()
	e.do("GET", "/api/activity", nil)
	e.do("GET", "/api/settings", nil)
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v while rtorrent hung", d)
	}
}

func TestHomeUnreachableRtorrentAppearsAfterThirtySeconds(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "a"))
	e.fake.DropBefore("d.multicall2", 100) // every poll from now on times out
	e.store.Poll(context.Background())
	if h := e.home(); len(h.Attention) != 0 {
		t.Fatalf("just failed: %+v", h.Attention)
	}
	e.clock.Advance(40 * time.Second)
	h := e.home()
	if len(h.Attention) != 1 || h.Attention[0].Kind != "rtorrent_unreachable" || h.Attention[0].Reason != "rtorrent hasn't answered for 40 s" {
		t.Errorf("attention = %+v", h.Attention)
	}
}

func addActivity(t *testing.T, e *env, kind string, at time.Time, hash, name, detail string) {
	t.Helper()
	if _, err := e.db.AddActivity(db.Activity{At: at.Unix(), Kind: kind, Hash: hash, Name: name, Detail: detail}); err != nil {
		t.Fatal(err)
	}
}

func TestTodayAndWeekUseTheServersLocalDays(t *testing.T) {
	loc := time.FixedZone("test", -8*3600)
	e := newEnv(t, func(d *Deps) { d.Location = loc })
	e.signIn()
	// The clock is 00:30 on 15 Nov 2023 local, which is 08:30 UTC the same day.
	want := time.Date(2023, 11, 15, 0, 30, 0, 0, loc)
	e.clock.Advance(want.Sub(e.clock.Now()))

	addActivity(t, e, "finished", time.Date(2023, 11, 14, 23, 59, 59, 0, loc), "A", "a", "1000") // yesterday, local
	addActivity(t, e, "finished", time.Date(2023, 11, 15, 0, 0, 0, 0, loc), "B", "b", "250")     // today, local
	addActivity(t, e, "finished", time.Date(2023, 11, 15, 0, 10, 0, 0, loc), "C", "c", "50")
	addActivity(t, e, "added", time.Date(2023, 11, 15, 0, 5, 0, 0, loc), "B", "b", "TV")
	addActivity(t, e, "added", time.Date(2023, 11, 14, 12, 0, 0, 0, loc), "A", "a", "")
	addActivity(t, e, "finished", time.Date(2023, 11, 8, 23, 0, 0, 0, loc), "OLD", "old", "999") // 8 local days ago: outside
	addActivity(t, e, "finished", time.Date(2023, 11, 9, 0, 0, 1, 0, loc), "EDGE", "edge", "7")  // first second of the oldest day
	addActivity(t, e, "labelled", time.Date(2023, 11, 15, 0, 6, 0, 0, loc), "B", "b", "TV")
	addActivity(t, e, "finished", time.Date(2023, 11, 15, 0, 20, 0, 0, loc), "NOSIZE", "n", "")

	h := e.home()
	if h.Today.Added != 1 || h.Today.Finished != 3 {
		t.Errorf("today = %+v", h.Today)
	}
	days := []string{"2023-11-09", "2023-11-10", "2023-11-11", "2023-11-12", "2023-11-13", "2023-11-14", "2023-11-15"}
	if len(h.Week) != 7 {
		t.Fatalf("week = %+v", h.Week)
	}
	wantFin := []int{1, 0, 0, 0, 0, 1, 3}
	wantBytes := []int64{7, 0, 0, 0, 0, 1000, 300}
	for i, d := range h.Week {
		if d.Day != days[i] || d.Finished != wantFin[i] || d.Bytes != wantBytes[i] {
			t.Errorf("week[%d] = %+v, want %s %d %d", i, d, days[i], wantFin[i], wantBytes[i])
		}
	}
}

func TestHomeDefaultsToTheMachinesLocalZone(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := e.home()
	last := h.Week[6].Day
	if want := e.clock.Now().In(time.Local).Format("2006-01-02"); last != want {
		t.Errorf("last day %s, want %s", last, want)
	}
}

func TestActivityListing(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	at := e.clock.Now()
	for i := 0; i < 210; i++ {
		kind := "finished"
		if i%3 == 0 {
			kind = "added"
		}
		addActivity(t, e, kind, at.Add(time.Duration(i)*time.Second), "H", "n", "")
	}
	type page struct {
		Items []db.Activity `json:"items"`
		Next  int64         `json:"next"`
	}
	get := func(q string) (page, int) {
		r := e.do("GET", "/api/activity"+q, nil)
		var p page
		if r.status == 200 {
			r.json(t, &p)
		}
		return p, r.status
	}
	if p, st := get(""); st != 200 || len(p.Items) != 50 || p.Next != p.Items[49].ID || p.Items[0].ID < p.Items[1].ID {
		t.Errorf("default: status %d, %d items, next %d", st, len(p.Items), p.Next)
	}
	if p, _ := get("?limit=1000"); len(p.Items) != 200 {
		t.Errorf("cap: %d items", len(p.Items))
	}
	if p, _ := get("?limit=3"); len(p.Items) != 3 {
		t.Errorf("limit=3: %d items", len(p.Items))
	}
	p, _ := get("?limit=10&kinds=added")
	if len(p.Items) != 10 {
		t.Fatalf("kinds: %d", len(p.Items))
	}
	for _, it := range p.Items {
		if it.Kind != "added" {
			t.Errorf("kind %q in an added-only list", it.Kind)
		}
	}
	if p, _ := get("?limit=200&kinds=added,finished"); len(p.Items) != 200 {
		t.Errorf("two kinds: %d", len(p.Items))
	}
	if p, _ := get("?limit=200&kinds=nothing"); len(p.Items) != 0 || p.Next != 0 {
		t.Errorf("unknown kind: %+v", p)
	}
	// Paging: before is an activity ID.
	first, _ := get("?limit=5")
	second, _ := get("?limit=5&before=" + itoa(first.Next))
	if len(second.Items) != 5 || second.Items[0].ID >= first.Next {
		t.Errorf("second page: %+v after %d", second, first.Next)
	}
	for _, q := range []string{"?limit=0", "?limit=-1", "?limit=abc", "?before=x", "?before=-3"} {
		if _, st := get(q); st != 400 {
			t.Errorf("%s: %d, want 400", q, st)
		}
	}
	if p, _ := get("?limit=5"); p.Items == nil {
		t.Error("items must be a list")
	}
}

func TestActivityListingFilteredToOneTorrent(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	at := e.clock.Now()
	mine, other := strings.Repeat("AB", 20), strings.Repeat("CD", 20)
	for i := 0; i < 8; i++ {
		hash, kind := mine, "finished"
		if i%2 == 1 {
			hash, kind = other, "added"
		}
		addActivity(t, e, kind, at.Add(time.Duration(i)*time.Second), hash, "n", "")
	}
	type page struct {
		Items []db.Activity `json:"items"`
		Next  int64         `json:"next"`
	}
	get := func(q string) (page, int) {
		r := e.do("GET", "/api/activity"+q, nil)
		var p page
		if r.status == 200 {
			r.json(t, &p)
		}
		return p, r.status
	}
	p, st := get("?hash=" + mine)
	if st != 200 || len(p.Items) != 4 {
		t.Fatalf("filter: status %d, %d items", st, len(p.Items))
	}
	for _, it := range p.Items {
		if it.Hash != mine {
			t.Errorf("row of %s in %s's list", it.Hash, mine)
		}
	}
	first, _ := get("?limit=2&hash=" + mine)
	second, _ := get("?limit=2&hash=" + mine + "&before=" + itoa(first.Next))
	if len(first.Items) != 2 || first.Next == 0 || len(second.Items) != 2 || second.Items[0].ID >= first.Next || second.Items[0].Hash != mine {
		t.Errorf("paging: %+v then %+v", first, second)
	}
	if k, _ := get("?hash=" + other + "&kinds=added"); len(k.Items) != 4 {
		t.Errorf("hash with kinds: %d items", len(k.Items))
	}
	if k, _ := get("?hash=" + mine + "&kinds=added"); len(k.Items) != 0 || k.Items == nil {
		t.Errorf("hash with another torrent's kind: %+v", k)
	}
	for _, q := range []string{"?hash=" + strings.Repeat("EF", 20), "?hash=nothex", "?hash=" + strings.Repeat("Z", 40)} {
		if p, st := get(q); st != 200 || p.Items == nil || len(p.Items) != 0 {
			t.Errorf("%s: status %d, %+v, want an empty list", q, st, p)
		}
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestRetryRunsTheMoveThroughTheLabelRoute(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.moverOn()
	e.fake.FS.MkdirAll("/media/TV")
	x := torrent("H1", "a.mkv")
	x.Custom["1"] = "TV"
	e.add(x)
	// The mover tries a labelled torrent by itself as soon as it appears. With
	// no file yet that attempt fails and is over before the retry is sent;
	// otherwise the two race and the retry can be refused as "being moved".
	e.settle()
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	if err := e.db.UpsertProblem(db.Problem{Kind: "move_failed", Hash: "H1", Name: "a.mkv", Reason: "The folder is full.", Since: 5}); err != nil {
		t.Fatal(err)
	}
	r, ups := e.postAction(map[string]any{"kind": "retry", "hashes": []string{"H1"}})
	if r.status != 202 || len(ups) != 1 || ups[0].State != queue.StateDone {
		t.Fatalf("%d %s %+v", r.status, r.body, ups)
	}
	if !e.fake.FS.Exists("/media/TV/a.mkv") || e.fake.FS.Exists("/data/dl/a.mkv") {
		t.Error("the retry did not move the files to the label's folder")
	}
	e.settle()
	if ps, _ := e.db.OpenProblems(); len(ps) != 0 {
		t.Errorf("the problem is still open: %+v", ps)
	}
}

func TestRetryWithNoLabelSaysWhy(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.moverOn()
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	e.add(torrent("H1", "a.mkv"))
	// Adding the first torrent makes the mover sweep again; let that finish
	// so its queue traffic is not mistaken for the retry's.
	e.settle()
	noTraffic := e.noQueueTraffic()
	r := e.do("POST", "/api/actions", map[string]any{"kind": "retry", "hashes": []string{"H1"}})
	noTraffic()
	if r.status != 400 || r.errText(t) != "The torrent has no label." {
		t.Errorf("%d %s", r.status, r.body)
	}
	if r := e.do("POST", "/api/actions", map[string]any{"kind": "retry", "hashes": []string{"NOPE"}}); r.status != 400 {
		t.Errorf("unknown hash: %d", r.status)
	}
}

func TestHomeSinceCountsExactlyFromTheClientsMidnight(t *testing.T) {
	loc := time.FixedZone("test", -8*3600)
	e := newEnv(t, func(d *Deps) { d.Location = loc })
	e.signIn()
	now := time.Date(2023, 11, 15, 12, 0, 0, 0, loc)
	e.clock.Advance(now.Sub(e.clock.Now()))
	// The client's midnight is an hour later than the server's.
	since := time.Date(2023, 11, 15, 1, 0, 0, 0, loc)
	addActivity(t, e, "added", since.Add(-time.Second), "BEFORE", "b", "")
	addActivity(t, e, "added", since, "EDGE", "e", "")
	addActivity(t, e, "finished", since.Add(time.Minute), "F", "f", "10")
	addActivity(t, e, "labelled", since.Add(time.Minute), "L", "l", "TV")
	addActivity(t, e, "finished", now.Add(time.Hour), "FUTURE", "x", "1")
	get := func(q string) homeResp {
		r := e.do("GET", "/api/home"+q, nil)
		if r.status != 200 {
			t.Fatalf("%s: %d %s", q, r.status, r.body)
		}
		var h homeResp
		r.json(t, &h)
		return h
	}
	if h := get("?since=" + strconv.FormatInt(since.Unix(), 10)); h.Today.Added != 1 || h.Today.Finished != 1 {
		t.Errorf("since: today = %+v", h.Today)
	}
	// Without it, or with a bad value, the server's own day counts.
	for _, q := range []string{"", "?since=", "?since=abc", "?since=-5", "?since=0", "?since=1.5"} {
		if h := get(q); h.Today.Added != 2 || h.Today.Finished != 1 {
			t.Errorf("%q: today = %+v", q, h.Today)
		}
	}
}

func TestHomeSinceCountsMoreThanAThousandRowsExactly(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	now := e.clock.Now()
	for i := 0; i < 1500; i++ {
		addActivity(t, e, "added", now.Add(-time.Duration(i%50)*time.Second), "n", "h", "")
	}
	for i := 0; i < 1203; i++ {
		addActivity(t, e, "finished", now.Add(-time.Minute), "n", "h", "5")
	}
	r := e.do("GET", "/api/home?since="+strconv.FormatInt(now.Add(-time.Hour).Unix(), 10), nil)
	var h homeResp
	r.json(t, &h)
	if h.Today.Added != 1500 || h.Today.Finished != 1203 {
		t.Errorf("today = %+v", h.Today)
	}
}

func TestHomeWeekUsesTheBrowsersTimeZone(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.Location = time.UTC })
	// 7 pm Thursday in Los Angeles is already Friday for a server on UTC.
	now := time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC)
	e.clock.Advance(now.Sub(e.clock.Now()))
	e.signIn()
	addActivity(t, e, "finished", now.Add(-time.Hour), "LATE", "l", "5")   // Thu 6 pm there, Fri 02:00 UTC
	addActivity(t, e, "finished", now.Add(-10*time.Hour), "DAY", "d", "7") // Thu 9 am there, Thu 17:00 UTC
	addActivity(t, e, "finished", now.Add(-22*time.Hour), "WED", "w", "1") // Wed 9 pm there, Thu 05:00 UTC
	get := func(q string) homeResp {
		r := e.do("GET", "/api/home"+q, nil)
		if r.status != 200 {
			t.Fatalf("%s: %d %s", q, r.status, r.body)
		}
		var h homeResp
		r.json(t, &h)
		return h
	}
	h := get("?tz=America%2FLos_Angeles")
	if h.Week[6].Day != "2026-11-26" || h.Week[6].Finished != 2 || h.Week[6].Bytes != 12 || h.Week[5].Finished != 1 || h.Today.Finished != 2 {
		t.Errorf("in Los Angeles: week = %+v today = %+v", h.Week[5:], h.Today)
	}
	// Without a zone, or with one that doesn't exist, the server's days stand.
	for _, q := range []string{"", "?tz=", "?tz=Mars%2FOlympus", "?tz=..%2F..%2Fetc%2Fpasswd"} {
		h := get(q)
		if h.Week[6].Day != "2026-11-27" || h.Week[6].Finished != 1 || h.Week[5].Finished != 2 {
			t.Errorf("%q: week = %+v", q, h.Week[5:])
		}
	}
}
