package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"getagos.app/agos/internal/follow"
)

// fromName posts text to /api/shows/from-name.
func (e *env) fromName(text string) (*resp, fromNameBody) {
	e.t.Helper()
	r := e.do("POST", "/api/shows/from-name", map[string]any{"text": text})
	var b fromNameBody
	if r.status == 200 {
		r.json(e.t, &b)
	}
	return r, b
}

func TestFromNameReadsAPastedPath(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, text := range []string{
		`/Users/someone/Downloads/Zephyr.Harbour.S02E05.1080p.WEB-DL.DDP5.1.H.264-GRP.[XYZ].torrent`,
		`'/Users/someone/Down\ loads/Zephyr.Harbour.S02E05.1080p.WEB-DL.DDP5.1.H.264-GRP\[XYZ\].torrent'`,
		`"C:\Torrents\Zephyr.Harbour.S02E05.1080p.WEB-DL.DDP5.1.H.264-GRP [XYZ].torrent"`,
		"  Zephyr.Harbour.S02E05.1080p.WEB-DL.DDP5.1.H.264-GRP.torrent \n",
	} {
		r, b := e.fromName(text)
		if r.status != 200 {
			t.Fatalf("%s: %d %s", text, r.status, r.body)
		}
		want := fromNameBody{
			Name: "Zephyr Harbour",
			Spec: follow.Show{
				Kind:  follow.KindEpisodes,
				Match: follow.Match{Mode: "starts", Words: []string{"zephyr", "harbour"}}, Feeds: []int64{},
				Copies: "best", Quality: []string{"1080p"}, Wait: 10800, From: "next", Later: "ignore",
			},
			Read: nameRead{Title: "Zephyr Harbour", Resolution: "1080p", Kind: "episode"},
		}
		want.Spec.Extras.HDR = true
		if !reflect.DeepEqual(b, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", text, b, want)
		}
		if err := b.Spec.Validate(); err != nil {
			t.Errorf("%s: the spec is not valid: %v", text, err)
		}
	}
}

func TestFromNameExactJSON(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r := e.do("POST", "/api/shows/from-name", map[string]any{"text": "Zephyr.Harbour.S02E05.2160p.WEB-DL.DV.HDR.H.265-GRP"})
	want := `{"name":"Zephyr Harbour","spec":{"kind":"episodes","match":{"mode":"starts","words":["zephyr","harbour"]},"feeds":[],"copies":"best",` +
		`"quality":["2160p"],"extras":{"hdr":true,"remux":false,"surround":false},"wait":10800,"from":"next","later":"ignore",` +
		`"label":"","since":0},"read":{"title":"Zephyr Harbour","resolution":"2160p","hdr":"DV.HDR","kind":"episode","known":false}}`
	if got := strings.TrimSpace(string(r.body)); r.status != 200 || got != want {
		t.Errorf("%d\n got %s\nwant %s", r.status, got, want)
	}
}

func TestFromNameKnownUsesTheFeedsTitle(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://feed.example/rss"))
	e.storeItem(fid, "Quiet Lanterns (2024) - S01E02 [ 2026 ] [ MKV | H.264 | WEB-DL | 1080p ] [ Uploader: Anonymous ] [ Quiet.Lanterns.2024.S01E02.1080p.WEB-DL-GRP ]")

	r, b := e.fromName("quiet.lanterns.2024.s01e03.720p.hdtv.x264-grp.torrent")
	if r.status != 200 || !b.Read.Known || b.Name != "Quiet Lanterns (2024)" || b.Read.Title != "Quiet Lanterns (2024)" ||
		!reflect.DeepEqual(b.Spec.Match, follow.Match{Mode: "is", Words: []string{"quiet", "lanterns", "2024"}}) ||
		!reflect.DeepEqual(b.Spec.Quality, []string{"720p"}) {
		t.Errorf("known: %d %+v", r.status, b)
	}

	r, b = e.fromName("Quiet.Lanterns.S01E03.720p.HDTV.x264-GRP")
	if r.status != 200 || b.Read.Known || b.Spec.Match.Mode != "starts" ||
		!reflect.DeepEqual(b.Spec.Match.Words, []string{"quiet", "lanterns"}) {
		t.Errorf("another series key is not known: %+v", b)
	}
}

func TestFromNameReadsAFilm(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r, b := e.fromName("The.Brass.Orchard.2026.2160p.UHD.BluRay.REMUX.DV.HDR.HEVC-GRP")
	if r.status != 200 || b.Name != "The Brass Orchard (2026)" || b.Read.Kind != "film" || b.Read.HDR != "DV.HDR" || b.Spec.Kind != "any" ||
		!reflect.DeepEqual(b.Spec.Match, follow.Match{Mode: "starts", Words: []string{"the", "brass", "orchard", "2026"}}) ||
		!reflect.DeepEqual(b.Spec.Quality, []string{"2160p"}) {
		t.Errorf("film: %d %+v", r.status, b)
	}
}

func TestFromNameReadsAnApp(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r, b := e.fromName("Odyssey.Reader.v3.1.2.macOS-GRP")
	if r.status != 200 || b.Name != "Odyssey Reader" || b.Read.Kind != "other" || b.Read.Resolution != "" || b.Spec.Kind != "any" ||
		!reflect.DeepEqual(b.Spec.Match, follow.Match{Mode: "starts", Words: []string{"odyssey", "reader"}}) ||
		len(b.Spec.Quality) != 0 {
		t.Errorf("app: %d %+v", r.status, b)
	}
	// The follow it builds takes the next version too.
	if !b.Spec.Matches("odyssey reader v3 1 3 macos grp") {
		t.Error("the app's follow does not match its next version")
	}
}

func TestFromNameBareTitleIsAnyQuality(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r, b := e.fromName("moss and the tide")
	if r.status != 200 || b.Name != "Moss and the Tide" || b.Read.Resolution != "" || b.Read.HDR != "" ||
		!reflect.DeepEqual(b.Spec.Quality, []string{}) || b.Spec.Validate() != nil {
		t.Errorf("bare title: %d %+v", r.status, b)
	}
	raw, _ := json.Marshal(b.Spec)
	if !strings.Contains(string(raw), `"quality":[]`) || !strings.Contains(string(raw), `"feeds":[]`) {
		t.Errorf("empty lists should be [] not null: %s", raw)
	}
}

func TestFromNameRefusesJunk(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, text := range []string{"", "   ", "!!!", "/Users/someone/Downloads/", ".torrent", `"[XYZ]"`, strings.Repeat("a.", 600)} {
		r := e.do("POST", "/api/shows/from-name", map[string]any{"text": text})
		if r.status != 422 || r.errText(t) != "Couldn't read a name from that." {
			t.Errorf("%q: %d %s", text, r.status, r.body)
		}
	}
	if r := e.do("POST", "/api/shows/from-name", map[string]any{"name": "x"}); r.status != 400 {
		t.Errorf("an unknown field: %d", r.status)
	}
}

func TestCleanPastedName(t *testing.T) {
	for in, want := range map[string]string{
		`/a/b/Name.S01E01.1080p-GRP.[XYZ].torrent`:                         "Name.S01E01.1080p-GRP",
		`Name.S01E01\ \(Extended\)\[XYZ\]`:                                 "Name.S01E01 (Extended)",
		`D:\dl\Name.S01E01.torrent`:                                        "Name.S01E01",
		"`Name.S01E01`":                                                    "Name.S01E01",
		"Show - S01E01 [ 2026 ] [ MKV | 1080p ] [ Show.S01E01.1080p-GRP ]": "Show - S01E01 [ 2026 ] [ MKV | 1080p ] [ Show.S01E01.1080p-GRP ]",
	} {
		if got := cleanPastedName(in); got != want {
			t.Errorf("cleanPastedName(%q) = %q, want %q", in, got, want)
		}
	}
}

// Control and bidi characters never reach the name or the match words.
func TestFromNameDropsControlAndBidiCharacters(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, text := range []string{
		"Zephyr\x00Harbour.S02E05.1080p.WEB-DL-GRP",
		"Zephyr‮Harbour.S02E05.1080p.WEB-DL-GRP",
		"⁦Zephyr.Harbour⁩.S02E05.1080p.WEB-DL-GRP‏",
		"Zephyr\tHarbour.S02E05.1080p.WEB-DL-GRP",
	} {
		r, b := e.fromName(text)
		if r.status != 200 {
			t.Errorf("%q: %d %s", text, r.status, r.body)
			continue
		}
		for _, s := range append([]string{b.Name, b.Read.Title}, b.Spec.Match.Words...) {
			for _, c := range s {
				if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
					t.Errorf("%q: %q holds %U", text, s, c)
				}
			}
		}
	}
	if _, b := e.fromName("Zephyr\tHarbour.S02E05.1080p.WEB-DL-GRP"); b.Name != "Zephyr Harbour" {
		t.Errorf("a tab is a space: name %q", b.Name)
	}
	// A control character between two words parts them, as a space would.
	for _, text := range []string{"Zephyr\x00Harbour.S02E05.1080p.WEB-DL-GRP", "Zephyr\x1fHarbour.S02E05.1080p.WEB-DL-GRP"} {
		if _, b := e.fromName(text); strings.Join(b.Spec.Match.Words, " ") != "zephyr harbour" {
			t.Errorf("%q: words %q, want zephyr harbour", text, b.Spec.Match.Words)
		}
	}
}

func TestCleanPastedNameSpacesAControlCharacterBetweenWords(t *testing.T) {
	for in, want := range map[string]string{
		"Show\x00Name.S01E01":     "Show Name.S01E01",
		"Show\x00\x01Name.S01E01": "Show Name.S01E01",
		"Show.\x00Name.S01E01":    "Show.Name.S01E01",
		"\x00Show.S01E01\x00":     "Show.S01E01",
		"Sho\u00adw.S01E01":       "Show.S01E01", // a format character is only dropped
	} {
		if got := cleanPastedName(in); got != want {
			t.Errorf("cleanPastedName(%q) = %q, want %q", in, got, want)
		}
	}
}
