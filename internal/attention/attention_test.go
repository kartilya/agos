package attention

import (
	"reflect"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/state"
)

const now = int64(1_700_000_000)

func base() Settings {
	return Settings{DownloadDir: "/data/dl", MoverEnabled: true, MinFreePercent: 10, StartedAt: now - 3600}
}

func healthy() state.Snapshot { return state.Snapshot{RtOK: true, LastOKAt: now} }

func tor(hash, name string, mod func(*client.Torrent)) client.Torrent {
	t := client.Torrent{Hash: hash, Name: name, Dir: "/data/dl", Size: 100, Done: 100, Complete: true, Active: true,
		Status: client.StatusSeeding, Added: now - 1000, Finished: now - 500, Label: "TV"}
	if mod != nil {
		mod(&t)
	}
	return t
}

func snapOf(ts ...client.Torrent) state.Snapshot {
	s := healthy()
	s.Torrents = ts
	return s
}

func kinds(items []Item) []string {
	out := []string{}
	for _, i := range items {
		out = append(out, i.Kind+":"+i.Hash)
	}
	return out
}

func TestItemsTorrentAndUnfiledConditions(t *testing.T) {
	cases := []struct {
		name string
		t    client.Torrent
		mod  func(*Settings)
		want []string
	}{
		{"errored torrent", tor("E", "bad", func(t *client.Torrent) { t.Status = client.StatusError; t.Message = "Tracker: [Failure]" }), nil, []string{"torrent_error:E"}},
		{"merely stopped", tor("S", "stopped", func(t *client.Torrent) { t.Status = client.StatusStopped; t.Active = false }), nil, nil},
		{"downloading", tor("D", "dl", func(t *client.Torrent) { t.Status = client.StatusDownloading; t.Complete = false; t.Label = "" }), nil, nil},
		{"unfiled", tor("U", "new", func(t *client.Torrent) { t.Label = "" }), nil, []string{"unfiled:U"}},
		{"unfiled but mover off", tor("U", "new", func(t *client.Torrent) { t.Label = "" }), func(s *Settings) { s.MoverEnabled = false }, nil},
		{"unfiled outside the download folder", tor("U", "new", func(t *client.Torrent) { t.Label = ""; t.Dir = "/media/TV" }), nil, nil},
		{"unfiled, folder unknown", tor("U", "new", func(t *client.Torrent) { t.Label = "" }), func(s *Settings) { s.DownloadDir = "" }, nil},
		{"unfiled multi-file torrent", tor("U", "pack", func(t *client.Torrent) { t.Label = ""; t.Multi = true; t.Dir = "/data/dl/pack" }), nil, []string{"unfiled:U"}},
		{"unfiled but incomplete", tor("U", "new", func(t *client.Torrent) { t.Label = ""; t.Complete = false; t.Status = client.StatusDownloading }), nil, nil},
		{"unfiled but checking", tor("U", "new", func(t *client.Torrent) { t.Label = ""; t.Status = client.StatusChecking; t.Hashing = true }), nil, nil},
		{"unfiled but moving", tor("U", "new", func(t *client.Torrent) { t.Label = ""; t.Status = client.StatusMoving }), nil, nil},
		{"labelled", tor("L", "ok", nil), nil, nil},
		{"excluded label hides an error", tor("E", "bad", func(t *client.Torrent) { t.Status = client.StatusError; t.Label = "Keep" }), func(s *Settings) { s.ExcludeLabel = "Keep" }, nil},
		{"other label does not", tor("E", "bad", func(t *client.Torrent) { t.Status = client.StatusError; t.Label = "TV" }), func(s *Settings) { s.ExcludeLabel = "Keep" }, []string{"torrent_error:E"}},
		{"empty exclude label matches nothing", tor("U", "new", func(t *client.Torrent) { t.Label = "" }), func(s *Settings) { s.ExcludeLabel = "" }, []string{"unfiled:U"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := base()
			if c.mod != nil {
				c.mod(&s)
			}
			got := kinds(Items(snapOf(c.t), nil, nil, s, nil, now))
			if len(got) == 0 {
				got = nil
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("items = %v, want %v", got, c.want)
			}
		})
	}
}

func TestItemActionsAndReasons(t *testing.T) {
	snap := snapOf(
		tor("E", "bad.mkv", func(t *client.Torrent) { t.Status = client.StatusError; t.Message = "Unregistered torrent" }),
		tor("U", "new.mkv", func(t *client.Torrent) { t.Label = "" }),
	)
	problems := []db.Problem{{Kind: "move_failed", Hash: "M", Name: "moved.mkv", Reason: "The folder is full.", Since: now - 60}}
	items := Items(snap, problems, nil, base(), nil, now)
	by := map[string]Item{}
	for _, i := range items {
		by[i.Kind] = i
	}
	if got := by["torrent_error"]; !reflect.DeepEqual(got.Actions, []string{"recheck", "remove"}) || got.Name != "bad.mkv" ||
		got.Reason != "Has an error: Unregistered torrent" {
		t.Errorf("torrent_error = %+v", got)
	}
	if got := by["unfiled"]; !reflect.DeepEqual(got.Actions, []string{"label"}) || got.Reason != "Finished, but has no label yet" || got.Since != now-500 {
		t.Errorf("unfiled = %+v", got)
	}
	if got := by["move_failed"]; !reflect.DeepEqual(got.Actions, []string{"retry", "moveTo"}) || got.Reason != "The folder is full." ||
		got.Hash != "M" || got.Since != now-60 {
		t.Errorf("move_failed = %+v", got)
	}
}

func TestOtherProblemKindsAreNotItems(t *testing.T) {
	got := Items(healthy(), []db.Problem{{Kind: "something_else", Hash: "X", Name: "x", Reason: "r", Since: 1}}, nil, base(), nil, now)
	if len(got) != 0 {
		t.Errorf("items = %+v", got)
	}
}

func TestRtorrentUnreachableOnlyAfterThirtySeconds(t *testing.T) {
	down := func(quiet int64) state.Snapshot { return state.Snapshot{RtOK: false, LastOKAt: now - quiet} }
	for _, c := range []struct {
		quiet int64
		want  string // "" for no item
	}{
		{0, ""}, {29, ""},
		{30, "rtorrent hasn't answered for 30 s"},
		{40, "rtorrent hasn't answered for 40 s"},
		{47, "rtorrent hasn't answered for 40 s"},
		{59, "rtorrent hasn't answered for 50 s"},
		{60, "rtorrent hasn't answered for 1 min"},
		{185, "rtorrent hasn't answered for 3 min"},
		{7300, "rtorrent hasn't answered for 2 h"},
	} {
		items := Items(down(c.quiet), nil, nil, base(), nil, now)
		switch {
		case c.want == "" && len(items) != 0:
			t.Errorf("quiet %d s: got %+v", c.quiet, items)
		case c.want != "" && (len(items) != 1 || items[0].Kind != "rtorrent_unreachable" || items[0].Reason != c.want || items[0].Since != now-c.quiet):
			t.Errorf("quiet %d s: got %+v, want reason %q", c.quiet, items, c.want)
		}
	}
	// Reachable again: nothing, whatever LastOKAt says.
	if got := Items(state.Snapshot{RtOK: true, LastOKAt: now - 500}, nil, nil, base(), nil, now); len(got) != 0 {
		t.Errorf("reachable: %+v", got)
	}
}

func TestRtorrentNeverAnsweredCountsFromStart(t *testing.T) {
	s := base()
	s.StartedAt = now - 20
	if got := Items(state.Snapshot{}, nil, nil, s, nil, now); len(got) != 0 {
		t.Errorf("20 s after start: %+v", got)
	}
	s.StartedAt = now - 45
	got := Items(state.Snapshot{}, nil, nil, s, nil, now)
	if len(got) != 1 || got[0].Reason != "rtorrent hasn't answered for 40 s" || got[0].Since != now-45 {
		t.Errorf("45 s after start: %+v", got)
	}
	s.StartedAt = 0
	if got := Items(state.Snapshot{}, nil, nil, s, nil, now); len(got) != 0 {
		t.Errorf("no baseline at all: %+v", got)
	}
}

func disk(path string, total, free int64, ago int64) Disk {
	return Disk{Path: path, Total: total, Free: free, CheckedAt: now - ago, LowSince: now - 600}
}

func TestDiskLow(t *testing.T) {
	s := base()
	for _, c := range []struct {
		name string
		d    Disk
		min  float64
		want string
	}{
		{"plenty free", disk("/data", 1000, 500, 10), 10, ""},
		{"exactly at the line", disk("/data", 1000, 100, 10), 10, ""},
		{"just under", disk("/data", 1000, 99, 10), 10, "The disk holding /data is 90% full"},
		{"96 percent", disk("/data", 1000, 40, 10), 10, "The disk holding /data is 96% full"},
		{"warning off", disk("/data", 1000, 1, 10), 0, ""},
		{"old reading is unknown, not an alarm", disk("/data", 1000, 1, 181), 10, ""},
		{"just fresh enough", disk("/data", 1000, 1, 180), 10, "The disk holding /data is 100% full"},
		{"never read", Disk{Path: "/data"}, 10, ""},
		{"zero size", disk("/data", 0, 0, 10), 10, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s.MinFreePercent = c.min
			items := Items(healthy(), nil, []Disk{c.d}, s, nil, now)
			if c.want == "" {
				if len(items) != 0 {
					t.Errorf("got %+v", items)
				}
				return
			}
			if len(items) != 1 || items[0].Kind != "disk_low" || items[0].Reason != c.want || items[0].Name != "/data" ||
				items[0].Since != now-600 || items[0].Hash != "" || len(items[0].Actions) != 0 {
				t.Errorf("got %+v, want reason %q", items, c.want)
			}
		})
	}
}

func TestDiskView(t *testing.T) {
	min := 10.0
	for _, c := range []struct {
		d     Disk
		state string
		pct   int
	}{
		{disk("/a", 1000, 500, 10), "ok", 50},
		{disk("/a", 1000, 50, 10), "low", 95},
		{disk("/a", 1000, 50, 400), "unknown", 95},
		{Disk{Path: "/a"}, "unknown", 0},
	} {
		v := View(c.d, min, now)
		if v.State != c.state || v.UsedPercent != c.pct {
			t.Errorf("View(%+v) = %+v, want %s %d", c.d, v, c.state, c.pct)
		}
	}
	if v := View(disk("/a", 1000, 1, 10), 0, now); v.State != "ok" {
		t.Errorf("warning off must read ok, got %q", v.State)
	}
}

func TestOrderAndDeterminism(t *testing.T) {
	snap := snapOf(
		tor("U2", "zeta", func(t *client.Torrent) { t.Label = ""; t.Finished = now - 100 }),
		tor("U1", "beta", func(t *client.Torrent) { t.Label = ""; t.Finished = now - 100 }),
		tor("U0", "old", func(t *client.Torrent) { t.Label = ""; t.Finished = now - 900 }),
		tor("E1", "err", func(t *client.Torrent) { t.Status = client.StatusError; t.Message = "x" }),
	)
	snap.RtOK, snap.LastOKAt = false, now-100
	problems := []db.Problem{{Kind: "move_failed", Hash: "M", Name: "m", Reason: "r", Since: now - 5}}
	disks := []Disk{disk("/data", 1000, 10, 5)}
	want := []string{"rtorrent_unreachable:", "disk_low:", "move_failed:M", "torrent_error:E1", "unfiled:U0", "unfiled:U1", "unfiled:U2"}
	for i := 0; i < 5; i++ {
		// Shuffle the input order; the output must not move.
		ts := append([]client.Torrent{}, snap.Torrents...)
		for j := range ts {
			k := (j + i) % len(ts)
			ts[j], ts[k] = ts[k], ts[j]
		}
		snap.Torrents = ts
		if got := kinds(Items(snap, problems, disks, base(), nil, now)); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: %v, want %v", i, got, want)
		}
	}
}

func TestItemsHasNoNilSlices(t *testing.T) {
	got := Items(healthy(), nil, nil, base(), nil, now)
	if got == nil {
		t.Error("Items returned nil, want an empty list")
	}
	items := Items(state.Snapshot{RtOK: false, LastOKAt: now - 100}, nil, nil, base(), nil, now)
	if items[0].Actions == nil {
		t.Error("Actions is nil, it would encode as null")
	}
}

// A tracker that refuses a torrent is not fixed by reading its files again,
// and that read is slow, so only removing is offered.
func TestTrackerErrorDoesNotOfferAHashCheck(t *testing.T) {
	snap := snapOf(
		tor("T", "gone.mkv", func(t *client.Torrent) {
			t.Status = client.StatusError
			t.Message = `Tracker: [Failure reason "Unregistered torrent"]`
		}),
		tor("F", "broken.mkv", func(t *client.Torrent) {
			t.Status = client.StatusError
			t.Message = "File chunk write error: No space left on device"
		}),
	)
	got := map[string][]string{}
	for _, i := range Items(snap, nil, nil, base(), nil, now) {
		if i.Kind == KindError {
			got[i.Hash] = i.Actions
		}
	}
	want := map[string][]string{"T": {"remove"}, "F": {"recheck", "remove"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("actions = %v, want %v", got, want)
	}
}

func TestRuleItemsMergeAndSortBeforeTorrentProblems(t *testing.T) {
	snap := snapOf(tor("U1", "new", func(t *client.Torrent) { t.Label = ""; t.Finished = now - 10 }))
	without := Items(snap, nil, nil, base(), nil, now)
	if got := kinds(without); !reflect.DeepEqual(got, []string{"unfiled:U1"}) {
		t.Fatalf("without rules: %v", got)
	}
	// A newer rule still sorts before an older unfiled torrent: kind comes first.
	rules := []Item{
		{Kind: KindRule, Name: "B", Since: now - 50, Actions: []string{"runRule"}, Rule: &RuleInfo{ID: 2}},
		{Kind: KindRule, Name: "A", Since: now - 9000, Actions: []string{"runRule"}, Rule: &RuleInfo{ID: 1}},
	}
	got := Items(snap, nil, nil, base(), rules, now)
	if len(got) != 3 || got[0].Name != "A" || got[1].Name != "B" || got[2].Kind != KindUnfiled {
		t.Fatalf("with rules: %+v", got)
	}
}

func TestUsedAfterFreeingBytes(t *testing.T) {
	d := disk("/data", 1000, 100, 0)
	from, to, ok := d.UsedAfter(300, now)
	if !ok || from != 90 || to != 60 {
		t.Errorf("UsedAfter = %d %d %v", from, to, ok)
	}
	if _, to, _ := d.UsedAfter(5000, now); to != 0 {
		t.Errorf("freeing more than is used: %d", to)
	}
	if _, _, ok := (Disk{Path: "/x"}).UsedAfter(1, now); ok {
		t.Error("an unread disk counted as known")
	}
}

func TestReasonsNameTheClient(t *testing.T) {
	set := base()
	set.ClientName = "qBittorrent"
	silent := state.Snapshot{RtOK: false, LastOKAt: now - 120}
	items := Items(silent, nil, nil, set, nil, now)
	if len(items) != 1 || items[0].Kind != KindUnreachable || items[0].Name != "qBittorrent" || items[0].Reason != "qBittorrent hasn't answered for 2 min" {
		t.Errorf("unreachable = %+v", items)
	}

	snap := snapOf(
		tor("E", "bad.mkv", func(t *client.Torrent) { t.Status = client.StatusError }),
		tor("F", "worse.mkv", func(t *client.Torrent) { t.Status = client.StatusError; t.Message = "  Tracker: gone " }),
	)
	items = Items(snap, nil, nil, set, nil, now)
	reasons := map[string]string{}
	for _, i := range items {
		reasons[i.Hash] = i.Reason
	}
	if reasons["E"] != "qBittorrent reports an error" || reasons["F"] != "Has an error: Tracker: gone" {
		t.Errorf("reasons = %v", reasons)
	}

	// No client name means rtorrent, as before.
	items = Items(silent, nil, nil, base(), nil, now)
	if len(items) != 1 || items[0].Name != "rtorrent" || items[0].Reason != "rtorrent hasn't answered for 2 min" {
		t.Errorf("default = %+v", items)
	}
}

func TestAWhitespaceOnlyMessageKeepsRtorrentsSentence(t *testing.T) {
	snap := snapOf(tor("E", "bad.mkv", func(t *client.Torrent) { t.Status = client.StatusError; t.Message = " " }))
	items := Items(snap, nil, nil, base(), nil, now)
	if len(items) != 1 || items[0].Reason != "Has an error: " {
		t.Errorf("items = %+v", items)
	}
}
