package rutorrent

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/release"
)

func TestReadRSS(t *testing.T) {
	r, err := ReadRSS("testdata")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Feeds) != 2 {
		t.Fatalf("feeds: %+v", r.Feeds)
	}
	f := r.Feeds[0]
	if f.Hash != "4237f1a6a27ba1d23ac85c136eb3c8e1" || f.Name != "Example feed" || !f.Enabled || f.URL != "https://feed.example/rss?passkey=EXAMPLE" {
		t.Errorf("%+v", f)
	}
	if r.Feeds[1].Enabled {
		t.Error("second feed is off")
	}
	if len(r.Filters) != 4 {
		t.Fatalf("filters: %d", len(r.Filters))
	}
	g := r.Filters[0]
	if g.Name != "24 in 24" || g.Pattern != `/^24.*in.*24.*(1080|2160)p.*$/i` || g.FeedHash != f.Hash ||
		!g.Enabled || !g.Start || !g.TitleCheck || g.DescCheck || g.LinkCheck || g.Label != "TV" || g.Interval != -1 {
		t.Errorf("%+v", g)
	}
	if r.Filters[1].FeedHash != "" || r.Filters[1].DescCheck {
		t.Errorf("empty rssHash and a bool flag: %+v", r.Filters[1])
	}
	if r.Filters[3].Exclude != "720p" {
		t.Errorf("%+v", r.Filters[3])
	}
	want := []Past{
		{Link: "https://feed.example/download/1/KEY/a.torrent", Hash: "79bbd9502cb9c5cebba86c4117d456154d5a92c6", At: 1777532526},
		{Link: "https://feed.example/download/2/KEY/b.torrent", Hash: "", At: 1777532600},
		{Link: "https://feed.example/download/3/KEY/c.torrent", Hash: "", At: 1777532700},
	}
	if !reflect.DeepEqual(r.History, want) {
		t.Errorf("history: %+v", r.History)
	}
}

func TestReadRSSMissingHistoryAndFolders(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "rss", "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRSS(dir); err == nil || !os.IsNotExist(unwrapAll(err)) {
		t.Errorf("no info or filters must be a not-exist error, got %v", err)
	}
	for _, n := range []string{"info", "filters"} {
		b, _ := os.ReadFile(filepath.Join("testdata", "rss", "cache", n))
		os.WriteFile(filepath.Join(cache, n), b, 0o644)
	}
	r, err := ReadRSS(dir)
	if err != nil || len(r.History) != 0 || len(r.Filters) != 4 {
		t.Errorf("a missing history is not an error: %v %+v", err, r)
	}
	os.WriteFile(filepath.Join(cache, "filters"), []byte("garbage"), 0o644)
	if _, err := ReadRSS(dir); err == nil {
		t.Error("garbage must be an error")
	}
}

func TestReadRSSRefusesHugeFile(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "rss", "cache")
	os.MkdirAll(cache, 0o755)
	for _, n := range []string{"info", "filters"} {
		b, _ := os.ReadFile(filepath.Join("testdata", "rss", "cache", n))
		os.WriteFile(filepath.Join(cache, n), b, 0o644)
	}
	f, _ := os.Create(filepath.Join(cache, "history"))
	f.Truncate(64<<20 + 1)
	f.Close()
	if _, err := ReadRSS(dir); err == nil {
		t.Error("a file over 64 MiB must be refused")
	}
}

func unwrapAll(err error) error {
	for {
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return err
		}
		err = u.Unwrap()
	}
}

const both = "2160p,1080p"

var realPatterns = []struct{ pattern, words, quality string }{
	{`/^24.*in.*24.*(1080|2160)p.*$/i`, "24 in 24", both},
	{`/^48.*hours.*(1080|2160)p.*$/i`, "48 hours", both},
	{`/^9-1-1.*(1080|2160)p.*$/i`, "9 1 1", both},
	{`/^90.*day.*(1080|2160)p.*$/i`, "90 day", both},
	{`/^Abbott.Elementary.*(1080|2160)p.*$/i`, "abbott elementary", both},
	{`/^amazing.*race.*(1080|2160)p.*$/i`, "amazing race", both},
	{`/^Beat.Bobby.Flay.*(1080|2160)p.*$/i`, "beat bobby flay", both},
	{`/^below.*deck.*(1080|2160)p.*$/i`, "below deck", both},
	{`/^cia.*2026.*(1080|2160)p.*$/i`, "cia 2026", both},
	{`/^chopped.*(1080|2160)p.*$/i`, "chopped", both},
	{`/^criminal.*minds.*(2160)p.*$/i`, "criminal minds", "2160p"},
	{`/^cross.*2024.*2160p.*$/i`, "cross 2024", "2160p"},
	{`/^dateline.*(1080|2160)p.*$/i`, "dateline", both},
	{`/^Doc.US.*(1080|2160)p.*$/i`, "doc us", both},
	{`/^.*drag.*race.*(1080|2160)p.*$/i`, "drag race", both},
	{`/^Elsbeth.*(1080|2160)p.*$/i`, "elsbeth", both},
	{`/^fbi.*(1080|2160)p.*$/i`, "fbi", both},
	{`/^fboy.*(1080|2160)p.*$/i`, "fboy", both},
	{`/^ghost.*adventures.*(1080|2160)p.*$/i`, "ghost adventures", both},
	{`/^Ghosts.US.*(1080|2160)p.*$/i`, "ghosts us", both},
	{`/^gold.*rush.*(1080|2160)p.*$/i`, "gold rush", both},
	{`/^.*got.*talent.*(1080|2160)p.*$/i`, "got talent", both},
	{`/^Greys.Anatomy.*(1080|2160)p.*$/i`, "greys anatomy", both},
	{`/^guys.*grocery.*(1080|2160)p.*$/i`, "guys grocery", both},
	{`/^hell.*kitchen.*(1080|2160)p.*$/i`, "hell kitchen", both},
	{`/^house.*hunters.*(1080|2160)p.*$/i`, "house hunters", both},
	{`/^imperfect.*women.*(2160)p.*$/i`, "imperfect women", "2160p"},
	{`/^knife.*edge.*(2160)p.*$/i`, "knife edge", "2160p"},
	{`/^law.*and.*order.*(1080|2160)p.*$/i`, "law and order", both},
	{`/^lioness.*(2160)p.*$/i`, "lioness", "2160p"},
	{`/^love.*island.*(1080|2160)p.*$/i`, "love island", both},
	{`/^married.*at.*first.*(1080|2160)p.*$/i`, "married at first", both},
	{`/^marshals.*2160p.*$/i`, "marshals", "2160p"},
	{`/^.*masterchef.*(1080|2160)p.*$/i`, "masterchef", both},
	{`/^Matlock.2024.*(1080|2160)p.*$/i`, "matlock 2024", both},
	{`/^mobland.*(2160)p.*$/i`, "mobland", "2160p"},
	{`/^monarch.*legacy.*monsters.*2160p.*$/i`, "monarch legacy monsters", "2160p"},
	{`/^moonshiner.*(1080|2160)p.*$/i`, "moonshiner", both},
	{`/^muderbot.*(1080|2160)p.*$/i`, "muderbot", both},
	{`/^ncis.*(2160)p.*$/i`, "ncis", "2160p"},
	{`/^naked.*afraid.*(1080|2160)p.*$/i`, "naked afraid", both},
	{`/terminal.*list.*(2160)p.*$/i`, "terminal list", "2160p"},
	{`/^Next.Level.Chef.*(1080|2160)p.*$/i`, "next level chef", both},
	{`/^.*oak.*island.*(1080|2160)p.*$/i`, "oak island", both},
	{`/^paradise.*2025.*2160p.*$/i`, "paradise 2025", "2160p"},
	{`/^.*real.*housewives.*(1080|2160)p.*$/i`, "real housewives", both},
	{`/skinwalker.*ranch.*(1080|2160)p.*$/i`, "skinwalker ranch", both},
	{`/^bachelor.*(1080|2160)p.*$/i`, "bachelor", both},
	{`/^The.Last.Thing.He.Told.Me.*(2160)p.*$/i`, "the last thing he told me", "2160p"},
	{`/last.*of.*us.*(2160)p.*$/i`, "last of us", "2160p"},
	{`/^The.Pitt.*(2160)p.*$/i`, "the pitt", "2160p"},
	{`/white.*lotus.*(2160)p.*$/i`, "white lotus", "2160p"},
	{`/^top.*chef.*(1080|2160)p.*$/i`, "top chef", both},
	{`/^tournament.*champions.*(1080|2160)p.*$/i`, "tournament champions", both},
	{`/traitors.*(1080|2160)p.*$/i`, "traitors", both},
	{`/^tyler.*perry.*(1080|2160)p.*$/i`, "tyler perry", both},
	{`/^vanderpump.*(1080|2160)p.*$/i`, "vanderpump", both},
	{`/^wicked.*tuna.*(1080|2160)p.*$/i`, "wicked tuna", both},
}

func TestConvertRealPatterns(t *testing.T) {
	if len(realPatterns) != 58 {
		t.Fatalf("the owner has 59 patterns, one by hand: table has %d", len(realPatterns))
	}
	for _, c := range realPatterns {
		got := Convert(Filter{Name: "Name of " + c.pattern, Pattern: c.pattern, Enabled: true, TitleCheck: true, Label: "TV"})
		if got.Show == nil {
			t.Errorf("%s: not converted: %s", c.pattern, got.Why)
			continue
		}
		s := got.Show
		if s.Kind != follow.KindEpisodes {
			t.Errorf("%s: kind %q, want episodes", c.pattern, s.Kind)
		}
		if err := s.Validate(); err != nil {
			t.Errorf("%s: %v", c.pattern, err)
		}
		if got.Why != "" {
			t.Errorf("%s: Why should be empty, got %q", c.pattern, got.Why)
		}
		if got.Name != "Name of "+c.pattern {
			t.Errorf("%s: name %q", c.pattern, got.Name)
		}
		// "starts" only when the words open the title with nothing between
		// them: /^abbott.elementary/, not /^amazing.*race/ or /^.*masterchef/.
		wantMode := "contains"
		if strings.HasPrefix(c.pattern, "/^") && !strings.HasPrefix(c.pattern, "/^.*") {
			words := c.pattern[2:]
			if i := strings.IndexAny(words, "("); i >= 0 {
				words = words[:i]
			}
			words = strings.TrimSuffix(strings.TrimSuffix(words, "2160p.*$/i"), ".*")
			if !strings.Contains(words, ".*") {
				wantMode = "starts"
			}
		}
		if s.Match.Mode != wantMode {
			t.Errorf("%s: mode %q, want %q", c.pattern, s.Match.Mode, wantMode)
		}
		if strings.Join(s.Match.Words, " ") != c.words {
			t.Errorf("%s: words %v want %q", c.pattern, s.Match.Words, c.words)
		}
		if strings.Join(s.Quality, ",") != c.quality {
			t.Errorf("%s: quality %v want %s", c.pattern, s.Quality, c.quality)
		}
		if s.Copies != "best" || s.Wait != 21600 || s.From != "next" || s.Later != "ignore" || !s.Extras.HDR || s.Extras.Remux || s.Extras.Surround || s.Label != "TV" {
			t.Errorf("%s: defaults %+v", c.pattern, s)
		}
	}
}

func TestConvertByHand(t *testing.T) {
	cases := []struct {
		f   Filter
		why string
	}{
		{Filter{Pattern: `/Americas\.Culinary\.Cup\.S\d{2}E\d{2}\.(1080|2160)p/i`, TitleCheck: true}, `Its pattern uses "\d{2}", which has no plain equivalent.`},
		{Filter{Pattern: `/^chopped.*(1080|2160)p.*$/i`, Exclude: "720p", TitleCheck: true}, "It excludes"},
		{Filter{Pattern: `/^(fbi|ncis).*$/i`, TitleCheck: true}, "(fbi|ncis)"},
		{Filter{Pattern: `/^chopped.*(1080|2160)p.*$/i`, TitleCheck: true, DescCheck: true}, "description"},
		{Filter{Pattern: `/^chopped.*(1080|2160)p.*$/i`, TitleCheck: true, LinkCheck: true}, "link"},
		{Filter{Pattern: `/^chopped.*(1080|2160)p.*$/i`, TitleCheck: false}, "title"},
		{Filter{Pattern: `/^chopped.*(1080|2160)p.*$/`, TitleCheck: true}, "case"},
		{Filter{Pattern: `^chopped`, TitleCheck: true}, "slashes"},
		{Filter{Pattern: ``, TitleCheck: true}, "no pattern"},
		{Filter{Pattern: `/^[a-c]hopped.*2160p.*$/i`, TitleCheck: true}, "[a-c]"},
		{Filter{Pattern: `/^chopped.*(1080|2160)p.*$/i`, TitleCheck: true, Label: "a,b"}, "label"},
		{Filter{Pattern: `/^chopped.*480p.*$/i`, TitleCheck: true}, "480p"},
	}
	for _, c := range cases {
		c.f.Name = "X"
		got := Convert(c.f)
		if got.Show != nil {
			t.Errorf("%q: should be by hand, got %+v", c.f.Pattern, got.Show)
			continue
		}
		if got.Name != "X" || got.Why == "" || !strings.Contains(got.Why, c.why) {
			t.Errorf("%q: why %q, want it to mention %q", c.f.Pattern, got.Why, c.why)
		}
		if !strings.HasSuffix(got.Why, ".") {
			t.Errorf("%q: Why should be a sentence: %q", c.f.Pattern, got.Why)
		}
	}
}

// ruTorrent matched the whole feed title; Agos matches the normalised series
// key. These are the titles the tracker really starts with.
func TestConvertedShowsMatchTrackerTitles(t *testing.T) {
	conv := func(p string) *follow.Show {
		t.Helper()
		c := Convert(Filter{Name: p, Pattern: p, TitleCheck: true})
		if c.Show == nil {
			t.Fatalf("%s: %s", p, c.Why)
		}
		return c.Show
	}
	yes := []struct{ pattern, title string }{
		{`/^Greys.Anatomy.*(1080|2160)p.*$/i`, "Grey's Anatomy"},
		{`/^9-1-1.*(1080|2160)p.*$/i`, "9-1-1"},
		{`/^Doc.US.*(1080|2160)p.*$/i`, "Doc (US)"},
		{`/^Ghosts.US.*(1080|2160)p.*$/i`, "Ghosts (US)"},
		{`/^law.*and.*order.*(1080|2160)p.*$/i`, "Law & Order: SVU"},
		{`/^amazing.*race.*(1080|2160)p.*$/i`, "The Amazing Race"},
		{`/^Matlock.2024.*(1080|2160)p.*$/i`, "Matlock (2024)"},
		{`/^fbi.*(1080|2160)p.*$/i`, "FBI: Most Wanted"},
		{`/^fbi.*(1080|2160)p.*$/i`, "FBI"},
		{`/^24.*in.*24.*(1080|2160)p.*$/i`, "24 in 24: Hospital Edition"},
		{`/^The.Last.Thing.He.Told.Me.*(2160)p.*$/i`, "The Last Thing He Told Me"},
		{`/^bachelor.*(1080|2160)p.*$/i`, "Bachelor in Paradise"},
		{`/^tournament.*champions.*(1080|2160)p.*$/i`, "Tournament of Champions"},
		{`/^paradise.*(2160)p.*$/i`, "Paradise (2025)"},
		{`/white.*lotus.*(2160)p.*$/i`, "The White Lotus"},
		{`/^.*oak.*island.*(1080|2160)p.*$/i`, "The Curse of Oak Island"},
	}
	for _, c := range yes {
		key := release.NormalizeTitle(c.title)
		if !conv(c.pattern).Matches(key) {
			t.Errorf("%s should match key %q", c.pattern, key)
		}
	}
	no := []struct{ pattern, title string }{
		{`/^Matlock.2024.*(1080|2160)p.*$/i`, "Matlock"},
		{`/^Doc.US.*(1080|2160)p.*$/i`, "Doc (AU)"},
		{`/^cross.*2024.*2160p.*$/i`, "Cross (2025)"},
		// Anchored at the start, as ruTorrent read them.
		{`/^paradise.*(2160)p.*$/i`, "Death in Paradise"},
		{`/^bachelor.*(1080|2160)p.*$/i`, "Married to a Bachelor"},
		{`/^bachelor.*(1080|2160)p.*$/i`, "The Bachelor"},
		{`/^paradise.*(2160)p.*$/i`, "The Paradise"},
	}
	for _, c := range no {
		if conv(c.pattern).Matches(release.NormalizeTitle(c.title)) {
			t.Errorf("%s should not match %q", c.pattern, c.title)
		}
	}
}

// Known gap: ruTorrent matched substrings, follow.Show matches whole words.
func TestWholeWordGap(t *testing.T) {
	s := Convert(Filter{Name: "m", Pattern: `/^moonshiner.*(1080|2160)p.*$/i`, TitleCheck: true}).Show
	if s.Matches(release.NormalizeTitle("Moonshiners")) {
		t.Log("moonshiner now matches moonshiners")
	} else {
		t.Log("moonshiner does not match the key \"moonshiners\" (whole words only)")
	}
}
