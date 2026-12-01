package follow

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/release"
)

func init() { Zone = time.UTC }

type caseItem struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Seen  int64  `json:"seen"`
}
type caseHad struct {
	Episode string `json:"episode"`
	Link    string `json:"link"`
	Hash    string `json:"hash"`
	At      int64  `json:"at"`
}
type caseWant struct {
	ID     int64  `json:"id"`
	Do     string `json:"do"`
	Reason string `json:"reason"`
}
type decideCase struct {
	Name  string          `json:"name"`
	Show  Show            `json:"show"`
	Items []caseItem      `json:"items"`
	Had   []caseHad       `json:"had"`
	Best  map[string]Best `json:"best"`
	Now   int64           `json:"now"`
	Want  []caseWant      `json:"want"`
}

func TestDecide(t *testing.T) {
	raw, err := os.ReadFile("testdata/decide_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []decideCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var items []Item
			for _, i := range c.Items {
				items = append(items, Item{ID: i.ID, Title: i.Title, Seen: i.Seen,
					Link: fmt.Sprintf("https://feed.example/t/%d", i.ID), R: release.Parse(i.Title)})
			}
			var had []Had
			for _, h := range c.Had {
				had = append(had, Had(h))
			}
			got := Decide(c.Show, items, had, c.Best, c.Now)
			var gotW []caseWant
			for _, d := range got {
				gotW = append(gotW, caseWant{d.ItemID, d.Do, d.Reason})
			}
			if fmt.Sprint(gotW) != fmt.Sprint(append([]caseWant(nil), c.Want...)) {
				t.Errorf("got  %+v\nwant %+v", gotW, c.Want)
			}
			if again := Decide(c.Show, items, had, c.Best, c.Now); fmt.Sprint(again) != fmt.Sprint(got) {
				t.Error("Decide is not repeatable")
			}
		})
	}
}

func TestDecideUntil(t *testing.T) {
	const t0 = int64(1000)
	it := func(id, seen int64, title string) Item {
		return Item{ID: id, Title: title, Seen: seen, Link: fmt.Sprint(id), R: release.Parse(title)}
	}
	title := "Severance - S01E02 [ 2026 ] [ MKV | H.265 | WEB-DL | 2160p ] [ Uploader: Anonymous ] [ Severance.S01E02.2160p.WEB-DL.H.265-GRP ]"
	s := Show{Match: Match{Mode: "is", Words: []string{"severance"}}, Wait: 7200}
	got := Decide(s, []Item{it(1, t0, title), it(2, t0+600, title)}, nil, nil, t0+1)
	for _, d := range got {
		if d.Do != "wait" || d.Until != t0+7200 {
			t.Errorf("got %+v, want wait until %d", d, t0+7200)
		}
	}
}

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		mode  string
		words []string
		key   string
		want  bool
	}{
		{"is", []string{"love", "island"}, "love island", true},
		{"is", []string{"love", "island"}, "love island us", false},
		{"starts", []string{"love", "island"}, "love island us", true},
		{"starts", []string{"love", "island"}, "the love island", false},
		{"starts", []string{"paradise"}, "the paradise", false},
		{"starts", []string{"the", "paradise"}, "the paradise", true},
		{"starts", []string{"the", "love"}, "love island", false},
		{"starts", []string{"love"}, "lovely", false},
		{"starts", []string{"tournament", "champions"}, "tournament of champions", false},
		{"contains", []string{"tournament", "champions"}, "tournament of champions", true},
		{"starts", []string{"paradise"}, "death in paradise", false},
		{"starts", []string{"island", "love"}, "island of love", false},
		{"starts", []string{"love", "island"}, "island love", false},
		{"contains", []string{"love", "island"}, "love island vips", true},
		{"contains", []string{"love", "island"}, "love in the island", true},
		{"contains", []string{"island", "love"}, "love island", false},
		{"contains", []string{"love"}, "gloves", false},
		{"is", nil, "anything", false},
	} {
		s := Show{Match: Match{Mode: c.mode, Words: c.words}}
		if got := s.Matches(c.key); got != c.want {
			t.Errorf("%s %v on %q = %v, want %v", c.mode, c.words, c.key, got, c.want)
		}
	}
}

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		s    Show
		want string
	}{
		{Show{Copies: "best", Quality: []string{"2160p", "1080p"}, Wait: 21600},
			"Get the best 2160p or 1080p copy of each new Severance episode, waiting up to 6 hours for a better one."},
		{Show{Copies: "first"}, "Get the first copy of each new Severance episode."},
		{Show{Copies: "every", Quality: []string{"2160p"}}, "Get every 2160p copy of each new Severance episode."},
		{Show{Copies: "best", From: "season"}, "Get the best copy of each Severance episode from this season on."},
		{Show{From: "everything"}, "Get the best copy of every Severance episode on your feeds."},
		{Show{Copies: "best", Wait: 7200, Later: "also"},
			"Get the best copy of each new Severance episode, waiting up to 2 hours for a better one, and a better one if it turns up later."},
		{Show{Copies: "first", Quality: []string{"2160p", "1080p", "720p"}, Later: "also"},
			"Get the first 2160p, 1080p or 720p copy of each new Severance episode, and a better one if it turns up later."},
		{Show{Kind: "episodes", Copies: "first"}, "Get the first copy of each new Severance episode."},
		{Show{Kind: "any", Copies: "first"}, "Get the first copy of each new Severance release."},
		{Show{Kind: "any", From: "season"}, "Get the best copy of each Severance release from this season on."},
		{Show{Kind: "any", From: "everything"}, "Get the best copy of every Severance release on your feeds."},
	} {
		if got := Describe(c.s, "Severance"); got != c.want {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}

func TestUsual(t *testing.T) {
	b := Best{Resolution: "2160p", HDR: "DV.HDR"}
	for _, c := range []struct {
		q    []string
		want Best
	}{
		{nil, b},
		{[]string{"2160p"}, b},
		{[]string{"720p", "1080p"}, Best{Resolution: "1080p"}},
	} {
		if got := Usual(Show{Quality: c.q}, b); got != c.want {
			t.Errorf("Usual(%v) = %+v, want %+v", c.q, got, c.want)
		}
	}
	if got := Usual(Show{}, Best{}); got != (Best{}) {
		t.Errorf("nothing remembered gave %+v", got)
	}
}

func TestValidate(t *testing.T) {
	ok := Show{Match: Match{Mode: "contains", Words: []string{"severance"}}, Copies: "best", Quality: []string{"2160p"}, Wait: 21600, Label: "tv"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("a good show: %v", err)
	}
	if err := (Show{Match: Match{Mode: "is", Words: []string{"x"}}}).Validate(); err != nil {
		t.Errorf("defaults (empty strings) must pass: %v", err)
	}
	for _, k := range []string{"", "episodes", "any"} {
		if err := (Show{Kind: k, Match: Match{Mode: "is", Words: []string{"x"}}}).Validate(); err != nil {
			t.Errorf("kind %q: %v", k, err)
		}
	}
	mut := func(f func(*Show)) Show { s := ok; f(&s); return s }
	for _, c := range []struct {
		name string
		s    Show
		want string
	}{
		{"no words", mut(func(s *Show) { s.Match.Words = nil }), "A show needs a name to look for."},
		{"blank words", mut(func(s *Show) { s.Match.Words = []string{" "} }), "A show needs a name to look for."},
		{"mode", mut(func(s *Show) { s.Match.Mode = "regex" }), "Choose whether the name is the whole title, starts it or is somewhere in it."},
		{"copies", mut(func(s *Show) { s.Copies = "all" }), "Choose the best, the first or every copy."},
		{"from", mut(func(s *Show) { s.From = "now" }), "Choose where to start: the next episode, this season or everything."},
		{"from, any", mut(func(s *Show) { s.Kind, s.From = "any", "now" }), "Choose where to start: the next release, this season or everything."},
		{"kind", mut(func(s *Show) { s.Kind = "films" }), "Choose whether to take episodes only or anything with this name."},
		{"later", mut(func(s *Show) { s.Later = "swap" }), "Choose whether to ignore a better copy later or get it too."},
		{"quality", mut(func(s *Show) { s.Quality = []string{"4k"} }), "Quality can be 2160p, 1080p or 720p."},
		{"repeat", mut(func(s *Show) { s.Quality = []string{"1080p", "1080p"} }), "Each quality can be chosen once."},
		{"wait", mut(func(s *Show) { s.Wait = 100 }), "Waiting can be none, 2 hours, 3 hours, 6 hours or 24 hours."},
	} {
		err := c.s.Validate()
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	if err := mut(func(s *Show) { s.Label = "a,b" }).Validate(); err == nil || !strings.Contains(err.Error(), "label") {
		t.Errorf("label with a comma: got %v", err)
	}
}
