package release

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// wantMap is the shape testdata/titles.json uses: only the fields a case
// names are compared.
func wantMap(r Release) map[string]any {
	return map[string]any{
		"title": r.Title, "key": r.Key, "season": r.Season, "episode": r.Episode,
		"episodeEnd": r.EpisodeEnd, "airDate": r.AirDate, "pack": r.Pack,
		"resolution": r.Resolution, "hdr": r.HDR, "remux": r.Remux, "repack": r.Repack,
		"format": r.Format, "source": r.Source, "surround": r.Surround,
		"episodeKey": r.EpisodeKey(), "unit": r.Unit(), "kind": r.Kind(), "year": r.Year,
		"version": r.Version(),
	}
}

func TestParseTable(t *testing.T) {
	raw, err := os.ReadFile("testdata/titles.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Title string         `json:"title"`
		Want  map[string]any `json:"want"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 40 {
		t.Fatalf("only %d cases, want at least 40", len(cases))
	}
	for _, c := range cases {
		got := wantMap(Parse(c.Title))
		for k, w := range c.Want {
			// JSON numbers decode as float64.
			if f, ok := w.(float64); ok {
				w = int(f)
			}
			if !reflect.DeepEqual(got[k], w) {
				t.Errorf("%s\n  %s = %#v, want %#v", c.Title, k, got[k], w)
			}
		}
	}
}

func TestParseKeepsNoTrackerNamesInFixtures(t *testing.T) {
	raw, _ := os.ReadFile("testdata/titles.json")
	for _, bad := range []string{"dalbot", "GeekBoy", "LifesSweet", "AnimeBot", "JCVD", "LazyRips", "jwshields"} {
		if contains(string(raw), bad) {
			t.Errorf("fixture holds an uploader name %q", bad)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestNotAReleaseHasNoEpisodeKey(t *testing.T) {
	r := Parse("Site news: maintenance tonight")
	if r.Season != -1 || r.AirDate != "" || r.EpisodeKey() != "" {
		t.Errorf("got %+v", r)
	}
}

func TestEveryCopyOfAFilmSharesAUnit(t *testing.T) {
	a := Parse("The.Odyssey.2026.2160p.UHD.BluRay.REMUX.DV.HDR-GRP")
	b := Parse("The.Odyssey.2026.1080p.WEB-DL.DDP5.1.H.264-OTHER")
	c := Parse("The Odyssey (2026) [ 2026 ] [ MKV | H.265 | BluRay | 2160p ] [ Uploader: Anonymous ] [ The.Odyssey.2026.2160p.BluRay.x265-GRP ]")
	if a.Unit() == "" || a.Unit() != b.Unit() || a.Unit() != c.Unit() {
		t.Errorf("units differ: %q %q %q", a.Unit(), b.Unit(), c.Unit())
	}
	if d := Parse("The.Odyssey.1997.1080p.BluRay.x264-GRP"); d.Unit() == a.Unit() {
		t.Error("two films of one name share a unit")
	}
}

func TestEachVersionOfAnAppIsItsOwnUnit(t *testing.T) {
	a := Parse("Odyssey.Reader.v3.1.2.macOS-GRP")
	b := Parse("Odyssey.Reader.v3.1.3.macOS-GRP")
	if a.Unit() == b.Unit() || a.Unit() != Parse("Odyssey.Reader.v3.1.2.macOS-GRP").Unit() {
		t.Errorf("units %q %q", a.Unit(), b.Unit())
	}
}

// One version of an app is one release whoever packed it and for whichever
// platform: the group, the platform and a repack or proper tag do not make a
// new unit.
func TestAReleaseUnitIsItsNameAndVersion(t *testing.T) {
	a := Parse("Odyssey.Reader.v3.1.2.macOS-GRP")
	for _, other := range []string{
		"Odyssey.Reader.v3.1.2.macOS-OTHER",
		"Odyssey.Reader.v3.1.2.Windows.x64-GRP",
		"Odyssey.Reader.v3.1.2.REPACK.macOS-GRP",
		"Odyssey.Reader.v3.1.2.macOS.PROPER-OTHER",
		"Odyssey.Reader.v3.1.2.macOS.REAL.PROPER-GRP",
	} {
		if u := Parse(other).Unit(); u != a.Unit() {
			t.Errorf("%s: unit %q, want %q", other, u, a.Unit())
		}
	}
	if want := "odyssey reader|release odyssey reader v3 1 2"; a.Unit() != want {
		t.Errorf("unit %q, want %q", a.Unit(), want)
	}
	for _, differs := range []string{"Odyssey.Reader.v3.1.3.macOS-GRP", "Odyssey.Writer.v3.1.2.macOS-GRP"} {
		if Parse(differs).Unit() == a.Unit() {
			t.Errorf("%s shares the unit %q", differs, a.Unit())
		}
	}
	// A "real" that is part of the name stays.
	if u := Parse("Real.Kettle.Guide.EPUB-GRP").Unit(); u != "real kettle guide|release real kettle guide" {
		t.Errorf("real in a name: %q", u)
	}
}

// A platform or format word that is part of the name stays in its unit; only
// the ones after the name are left out.
func TestAReleaseUnitKeepsTheWordsOfItsName(t *testing.T) {
	a := Parse("Linux.Distro.24.04.x64-GRP")
	if title, key := a.Named(); title != "Linux Distro" || key != "linux distro" {
		t.Errorf("named %q, %q", title, key)
	}
	if v := a.Version(); v != "24.04" {
		t.Errorf("version %q", v)
	}
	if want := "linux distro|release linux distro 24 04"; a.Unit() != want {
		t.Errorf("unit %q, want %q", a.Unit(), want)
	}
	for _, other := range []string{"Linux.Distro.24.04.x64-OTHER", "Linux.Distro.24.04.REPACK.arm64-GRP"} {
		if u := Parse(other).Unit(); u != a.Unit() {
			t.Errorf("%s: unit %q, want %q", other, u, a.Unit())
		}
	}
	if title, _ := Parse("Linux.Distro.x64-GRP").Named(); title != "Linux Distro" {
		t.Errorf("a name that starts with a platform word, no version: named %q", title)
	}
	if Parse("Distro.24.04.x64-GRP").Unit() == a.Unit() {
		t.Error("a release named without the platform word shares the unit")
	}
	if u := Parse("Mac.Kettle.Guide.v2.EPUB-GRP").Unit(); u != "mac kettle guide|release mac kettle guide v2" {
		t.Errorf("mac in a name: %q", u)
	}
}

func TestIsEpisodeUnit(t *testing.T) {
	for unit, want := range map[string]bool{
		"severance|s01e02":                  true,
		"severance|s02":                     true,
		"aew collision|2026-11-21":          true,
		"the odyssey 2026|film":             false,
		"odyssey reader|release odyssey r1": false,
		"":                                  false,
	} {
		if got := IsEpisodeUnit(unit); got != want {
			t.Errorf("IsEpisodeUnit(%q) = %v, want %v", unit, got, want)
		}
	}
}

func rel(res, hdr string, remux bool, format string) Release {
	return Release{Resolution: res, HDR: hdr, Remux: remux, Format: format}
}

func TestScoreOrder(t *testing.T) {
	order := []Release{
		rel("2160p", "DV.HDR", false, "WEB-DL"),
		rel("2160p", "HDR", false, "WEB-DL"),
		rel("2160p", "DV", false, "WEB-DL"),
		rel("2160p", "SDR", false, "WEB-DL"),
		rel("1080p", "SDR", true, "BluRay"),
		rel("1080p", "SDR", false, "WEB-DL"),
		rel("720p", "SDR", false, "WEB-DL"),
		rel("480p", "SDR", false, "WEB-DL"),
		rel("", "SDR", false, "WEB-DL"),
	}
	for i := 1; i < len(order); i++ {
		if Score(order[i-1]) <= Score(order[i]) {
			t.Errorf("Score(%+v)=%d should beat Score(%+v)=%d", order[i-1], Score(order[i-1]), order[i], Score(order[i]))
		}
	}
}

func TestScoreValues(t *testing.T) {
	r := Release{Resolution: "2160p", HDR: "DV.HDR", Format: "WEB-DL", Source: "AMZN", Repack: true}
	if got, want := Score(r), 4000+400+80+50+15; got != want {
		t.Errorf("Score = %d, want %d", got, want)
	}
	if got, want := Score(Release{Resolution: "1080p", HDR: "SDR", Remux: true, Format: "BluRay", Source: "MA"}), 3000+200+100+12; got != want {
		t.Errorf("Score = %d, want %d", got, want)
	}
}

func TestExtrasNeverBeatAResolutionStep(t *testing.T) {
	all := Extras{HDR: true, Remux: true, Surround: true}
	best1080 := Release{Resolution: "1080p", HDR: "DV.HDR", Remux: true, Repack: true, Format: "BluRay", Source: "AMZN", Surround: true}
	plain2160 := rel("2160p", "SDR", false, "")
	if Rank(best1080, all) >= Rank(plain2160, Extras{}) {
		t.Errorf("a 1080p copy with every extra outranks a plain 2160p")
	}
	if Rank(rel("1080p", "SDR", true, "BluRay"), Extras{Remux: true}) >= Rank(rel("2160p", "SDR", false, "WEB-DL"), Extras{}) {
		t.Error("remux extra lifted 1080p remux over 2160p SDR")
	}
}

func TestExtrasOrderCopiesInsideOneResolution(t *testing.T) {
	sdr := Release{Resolution: "2160p", HDR: "SDR", Format: "WEB-DL"}
	hdr := Release{Resolution: "2160p", HDR: "HDR", Format: "WEB-DL"}
	if Rank(hdr, Extras{HDR: true}) <= Rank(sdr, Extras{HDR: true}) {
		t.Error("HDR extra did not lift the HDR copy")
	}
	sur := Release{Resolution: "1080p", HDR: "SDR", Format: "WEB-DL", Surround: true}
	flat := Release{Resolution: "1080p", HDR: "SDR", Format: "WEB-DL"}
	if Rank(sur, Extras{Surround: true}) <= Rank(flat, Extras{Surround: true}) {
		t.Error("surround extra did not lift the surround copy")
	}
	if Rank(sur, Extras{}) != Rank(flat, Extras{}) {
		t.Error("surround counted with the extra off")
	}
}

func TestRealStepUp(t *testing.T) {
	a := Release{Resolution: "2160p", HDR: "SDR", Source: "AMZN", Format: "WEB-DL"}
	b := Release{Resolution: "2160p", HDR: "SDR", Source: "NF", Format: "WEB-DL"}
	if RealStepUp(a, b) || RealStepUp(b, a) {
		t.Error("two 2160p SDR copies from different sources are not a step up")
	}
	if !RealStepUp(rel("1080p", "SDR", false, ""), rel("2160p", "SDR", false, "")) {
		t.Error("2160p over 1080p is a step up")
	}
	if RealStepUp(rel("2160p", "SDR", false, ""), rel("1080p", "SDR", false, "")) {
		t.Error("1080p over 2160p is not")
	}
	if !RealStepUp(rel("2160p", "SDR", false, ""), rel("2160p", "HDR", false, "")) {
		t.Error("gaining HDR is a step up")
	}
	if !RealStepUp(rel("1080p", "SDR", false, ""), rel("1080p", "SDR", true, "")) {
		t.Error("gaining remux is a step up")
	}
}

func TestNormalizeTitle(t *testing.T) {
	for in, want := range map[string]string{
		"The Lowdown (2025)":                "the lowdown 2025",
		"Paramedics (AU)":                   "paramedics au",
		"Mike Judge's Beavis and Butt-Head": "mike judges beavis and butt head",
		"Law & Order":                       "law and order",
		"S.W.A.T.":                          "swat",
		"SWAT":                              "swat",
		"Still A Family":                    "still a family",
	} {
		if got := NormalizeTitle(in); got != want {
			t.Errorf("NormalizeTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseNeverPanics(t *testing.T) {
	for _, s := range []string{"", "[", "]", "[ ]", "] [", "S01E01", ".S01E01.", "- S01E01 [", "[ [ [ x ] ]", "2026.11.25", "S", "Season", "Show.Season.", "\x00\xff"} {
		Parse(s)
	}
}

func TestCopiesOfOneEpisodeShareAKeyWhateverTheGroupCalledTheShow(t *testing.T) {
	a := Parse("Some Show (2024) - S03E09 [ 2026 ] [ MKV | H.264 | WEB-DL | 1080p ] [ Uploader: Anonymous ] [ Some.Show.2024.S03E09.1080p.AMZN.WEB-DL.DDP5.1.H.264-AAA ]")
	b := Parse("Some Show (2024) - S03E09 [ 2026 ] [ MKV | H.264 | WEB-DL | 720p ] [ Uploader: Anonymous ] [ Some.Shw.S03E09.720p.WEB-DL.AAC2.0.H.264-BBB ]")
	if a.EpisodeKey() == "" || a.EpisodeKey() != b.EpisodeKey() {
		t.Errorf("keys differ: %q vs %q", a.EpisodeKey(), b.EpisodeKey())
	}
	if a.Resolution == b.Resolution {
		t.Error("quality should still come from each release name")
	}
}

func TestExtrasUseLowerCaseJSONNames(t *testing.T) {
	raw, err := json.Marshal(Extras{HDR: true, Remux: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"hdr":true,"remux":true,"surround":false}` {
		t.Fatalf("got %s", raw)
	}
}

func TestNamed(t *testing.T) {
	for in, want := range map[string][2]string{
		"Odyssey.Reader.v3.1.2.macOS-GRP":        {"Odyssey Reader", "odyssey reader"},
		"Kettle.Drum.Field.Guide.EPUB-GRP":       {"Kettle Drum Field Guide", "kettle drum field guide"},
		"Harbour.Lights.S02E03.1080p.WEB-DL-GRP": {"Harbour Lights", "harbour lights"},
		"The.Odyssey.2026.1080p.WEB-DL-GRP":      {"The Odyssey (2026)", "the odyssey 2026"},
		"Moss and the Tide":                      {"Moss and the Tide", "moss and the tide"},
	} {
		if title, key := Parse(in).Named(); title != want[0] || key != want[1] {
			t.Errorf("Named(%q) = %q, %q; want %q, %q", in, title, key, want[0], want[1])
		}
	}
}
