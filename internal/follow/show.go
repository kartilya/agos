// Package follow holds a followed show and the pure decision about which feed
// items to grab for it.
package follow

import (
	"errors"
	"fmt"
	"strings"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/release"
)

// Show is a follow: a standing name match on chosen feeds, kept until
// removed. It says what to look for and how to choose among copies of one
// unit. Kind says what it takes: "episodes" (the default, and every follow
// made before kinds existed) takes episodes and season packs only, each
// episode a unit (Release.EpisodeKey); "any" takes anything the name
// matches, films and other releases too (Release.Unit).
type Show struct {
	Kind    string         `json:"kind"` // "episodes" (default) | "any"
	Match   Match          `json:"match"`
	Feeds   []int64        `json:"feeds"`   // empty means every feed
	Copies  string         `json:"copies"`  // "best" (default) | "first" | "every"
	Quality []string       `json:"quality"` // any of "2160p","1080p","720p"; empty means anything
	Extras  release.Extras `json:"extras"`
	Wait    int            `json:"wait"`  // seconds: 0, 7200, 10800 (default with "best"), 21600, 86400
	From    string         `json:"from"`  // "next" (default) | "season" | "everything"
	Later   string         `json:"later"` // "ignore" (default) | "also"
	Label   string         `json:"label"`
	Since   int64          `json:"since"` // set by the server when the show is created, its From changes, or a "next" show is turned on
}

// Match says which series a show follows. Words are normalised words.
type Match struct {
	Mode  string   `json:"mode"`  // "is" | "starts" | "contains"
	Words []string `json:"words"` // at least one
}

// words returns the match words normalised, as a flat list of words.
func (m Match) words() []string {
	return strings.Fields(release.NormalizeTitle(strings.Join(m.Words, " ")))
}

// Matches reports whether a series key (Release.Key) is one this show follows.
func (s Show) Matches(key string) bool { return s.matcher()(key) }

// matcher is Matches with the words normalised once, for testing many keys.
func (s Show) matcher() func(key string) bool {
	want := s.Match.words()
	mode := s.Match.Mode
	return func(key string) bool {
		if len(want) == 0 {
			return false
		}
		have := strings.Fields(key)
		switch mode {
		case "is":
			return equalWords(have, want)
		case "starts":
			// The words open the title, as /^a b/ does: "paradise" does not
			// start "the paradise", nor "death in paradise".
			return len(have) >= len(want) && equalWords(have[:len(want)], want)
		case "contains":
			return inOrder(have, want)
		}
		return false
	}
}

// inOrder reports whether every word of want appears in have, in order.
func inOrder(have, want []string) bool {
	i := 0
	for _, w := range have {
		if i < len(want) && w == want[i] {
			i++
		}
	}
	return i == len(want)
}

func equalWords(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var qualities = []string{"2160p", "1080p", "720p"}

func in(v string, list ...string) bool {
	for _, l := range list {
		if v == l {
			return true
		}
	}
	return false
}

// Validate returns a plain sentence for the first thing wrong with s, judging
// the label by rtorrent's rule.
func (s Show) Validate() error { return s.ValidateWith(client.CheckLabel) }

// ValidateWith is Validate with the label judged by checkLabel, the rule of the
// client in use. A refused label gives ErrLabel.
func (s Show) ValidateWith(checkLabel func(string) error) error {
	n := 0
	for _, w := range s.Match.Words {
		if strings.TrimSpace(w) != "" {
			n++
		}
	}
	switch {
	case n == 0:
		return errors.New("A show needs a name to look for.")
	case !in(s.Kind, "", KindEpisodes, KindAny):
		return errors.New("Choose whether to take episodes only or anything with this name.")
	case !in(s.Match.Mode, "is", "starts", "contains"):
		return errors.New("Choose whether the name is the whole title, starts it or is somewhere in it.")
	case !in(s.Copies, "", "best", "first", "every"):
		return errors.New("Choose the best, the first or every copy.")
	case !in(s.From, "", "next", "season", "everything"):
		return errors.New("Choose where to start: the next " + s.noun() + ", this season or everything.")
	case !in(s.Later, "", "ignore", "also"):
		return errors.New("Choose whether to ignore a better copy later or get it too.")
	}
	seen := map[string]bool{}
	for _, q := range s.Quality {
		if !in(q, qualities...) {
			return errors.New("Quality can be 2160p, 1080p or 720p.")
		}
		if seen[q] {
			return errors.New("Each quality can be chosen once.")
		}
		seen[q] = true
	}
	if s.Wait != 0 && s.Wait != 7200 && s.Wait != 10800 && s.Wait != 21600 && s.Wait != 86400 {
		return errors.New("Waiting can be none, 2 hours, 3 hours, 6 hours or 24 hours.")
	}
	if s.Label != "" && checkLabel(s.Label) != nil {
		return ErrLabel
	}
	return nil
}

// ErrLabel is the refusal of a label by the rule Validate was given.
var ErrLabel = errors.New("A label can't contain a comma, semicolon, quote, backslash, brace, dollar sign or control character.")

// Follow kinds.
const (
	KindEpisodes = "episodes"
	KindAny      = "any"
)

// Takes is the follow's kind, "episodes" when it has none.
func (s Show) Takes() string {
	if s.Kind == KindAny {
		return KindAny
	}
	return KindEpisodes
}

func (s Show) any() bool { return s.Kind == KindAny }

// noun is what the follow takes, in a sentence: "episode" or "release".
func (s Show) noun() string {
	if s.any() {
		return "release"
	}
	return "episode"
}

// UnitOf is the unit a release is decided in for this follow, "" when the
// follow does not take it: the episode key for "episodes", Release.Unit for
// "any".
func (s Show) UnitOf(r release.Release) string {
	if s.any() {
		return r.Unit()
	}
	return r.EpisodeKey()
}

// kindOf is the release's kind as this follow sees it: "episode" or "" for an
// "episodes" follow, Release.Kind for "any".
func (s Show) kindOf(r release.Release) string {
	if s.any() {
		return r.Kind()
	}
	if r.EpisodeKey() != "" {
		return "episode"
	}
	return ""
}

func (s Show) copies() string {
	if s.Copies == "" {
		return "best"
	}
	return s.Copies
}

func (s Show) from() string {
	if s.From == "" {
		return "next"
	}
	return s.From
}

func (s Show) resolutionAllowed(res string) bool {
	return len(s.Quality) == 0 || in(res, s.Quality...)
}

// Describe says in one sentence what the show does.
func Describe(s Show, name string) string {
	what := "the best"
	switch s.copies() {
	case "first":
		what = "the first"
	case "every":
		what = "every"
	}
	q := ""
	if len(s.Quality) > 0 {
		q = joinOr(s.Quality) + " "
	}
	scope := "each new " + name + " " + s.noun()
	switch s.From {
	case "season":
		scope = "each " + name + " " + s.noun() + " from this season on"
	case "everything":
		scope = "every " + name + " " + s.noun() + " on your feeds"
	}
	out := "Get " + what + " " + q + "copy of " + scope
	if s.copies() == "best" && s.Wait > 0 {
		out += ", waiting up to " + hours(s.Wait) + " for a better one"
	}
	if s.Later == "also" {
		out += ", and a better one if it turns up later"
	}
	return out + "."
}

func joinOr(l []string) string {
	if len(l) == 1 {
		return l[0]
	}
	return strings.Join(l[:len(l)-1], ", ") + " or " + l[len(l)-1]
}

func hours(seconds int) string {
	h := seconds / 3600
	if h == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%d hours", h)
}
