package api

import (
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/release"
)

const (
	notAName       = "Couldn't read a name from that."
	maxPastedName  = 1000 // runes; more is not a torrent's name
	maxShowNameLen = 80
)

type fromNameRequest struct {
	Text string `json:"text"`
}

// nameRead is what POST /api/shows/from-name read out of the pasted text.
type nameRead struct {
	Title      string `json:"title"`
	Resolution string `json:"resolution"`
	HDR        string `json:"hdr"` // "" for SDR or none
	Kind       string `json:"kind"`
	Known      bool   `json:"known"` // a feed already lists this series
}

type fromNameBody struct {
	Name string      `json:"name"`
	Spec follow.Show `json:"spec"`
	Read nameRead    `json:"read"`
}

// showFromName turns a pasted torrent name (or a file path to one) into a new
// follow the form can show: a name, a complete spec and what was read. It
// stores nothing.
func (s *server) showFromName(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req fromNameRequest
	if !readJSON(w, r, &req) {
		return
	}
	text := cleanPastedName(req.Text)
	if text == "" || utf8.RuneCountInString(text) > maxPastedName {
		writeError(w, http.StatusUnprocessableEntity, notAName)
		return
	}
	rel := release.Parse(text)
	title, key := rel.Named()
	if key == "" {
		writeError(w, http.StatusUnprocessableEntity, notAName)
		return
	}
	title = titleCase(title)
	read := nameRead{Title: title, Resolution: rel.Resolution, Kind: rel.Kind()}
	if rel.HDR != "SDR" {
		read.HDR = rel.HDR
	}
	feedTitle, known, err := s.deps.DB.NewestTitle(key)
	if err != nil {
		s.fail(w, "looking up a pasted name", err)
		return
	}
	name := title
	sp := newFollow()
	// An episode or a season pack names a show: the follow takes its
	// episodes. Anything else names a release: the follow takes anything.
	sp.Kind = follow.KindAny
	if rel.Kind() == "episode" {
		sp.Kind = follow.KindEpisodes
	}
	if known {
		read.Known = true
		if t := release.Parse(feedTitle).Title; t != "" {
			name = t
		}
		sp.Match = follow.Match{Mode: "is", Words: strings.Fields(key)}
	} else {
		sp.Match = follow.Match{Mode: "starts", Words: strings.Fields(release.NormalizeTitle(title))}
	}
	if rel.Resolution == "2160p" || rel.Resolution == "1080p" || rel.Resolution == "720p" {
		sp.Quality = []string{rel.Resolution}
	}
	writeJSON(w, http.StatusOK, fromNameBody{Name: cutRunes(name, maxShowNameLen), Spec: sp, Read: read})
}

// newFollow is the form's new-follow spec (newSpec in web/src/lib/shows.ts)
// with any quality: every feed, the best copy waiting up to 3 hours, HDR worth
// more, from the next release on, a better copy later ignored, no label.
func newFollow() follow.Show {
	return follow.Show{
		Kind:    follow.KindEpisodes,
		Feeds:   []int64{},
		Copies:  "best",
		Quality: []string{},
		Extras:  release.Extras{HDR: true},
		Wait:    10800,
		From:    "next",
		Later:   "ignore",
	}
}

var (
	// reTrackerTag is a tracker's tag at the end of a file name: ".[XYZ]",
	// " [XYZ]". A spaced group ("[ Some.Name ]") is a feed title's, and stays.
	reTrackerTag = regexp.MustCompile(`[.\s_-]*\[[A-Za-z0-9][A-Za-z0-9._-]{0,29}\]$`)
	reTorrentExt = regexp.MustCompile(`(?i)\.torrent$`)
	reDrive      = regexp.MustCompile(`^[A-Za-z]:\\`)
)

// cleanPastedName takes what someone pasted down to the name in it: the first
// line, trimmed, without surrounding quotes or a shell's backslash escapes,
// the last part of a path, and no ".torrent" or tracker tag at the end.
// dropControls takes out control and format characters (NUL, bidi overrides
// and isolates, zero-width marks), which are never part of a name, and makes
// any space a plain one. A run of control characters between two letters or
// digits parts them, as a space would ("Show\x00Name" is "Show Name"); a
// format character is only dropped.
func dropControls(text string) string {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	var b strings.Builder
	var prev rune // the last rune kept
	gap := false  // a control character was dropped since prev
	for _, r := range text {
		switch {
		case unicode.IsControl(r) && !unicode.IsSpace(r):
			gap = true
			continue
		case unicode.Is(unicode.Cf, r):
			continue
		case unicode.IsSpace(r):
			r = ' '
		}
		if gap && word(prev) && word(r) {
			b.WriteRune(' ')
		}
		gap = false
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

func cleanPastedName(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = strings.TrimSpace(text[:i])
	}
	text = strings.TrimSpace(dropControls(text))
	for len(text) >= 2 && strings.ContainsRune(`"'`+"`", rune(text[0])) && text[len(text)-1] == text[0] {
		text = strings.TrimSpace(text[1 : len(text)-1])
	}
	// A shell escapes punctuation and spaces with a backslash ("\[", "\ ").
	// A Windows path uses backslashes as separators, so it keeps them.
	if !reDrive.MatchString(text) && !strings.HasPrefix(text, `\\`) {
		text = unescapeShell(text)
	}
	if i := strings.LastIndexAny(text, `/\`); i >= 0 {
		text = text[i+1:]
	}
	text = strings.TrimSpace(reTorrentExt.ReplaceAllString(text, ""))
	text = strings.TrimSpace(reTrackerTag.ReplaceAllString(text, ""))
	return text
}

// unescapeShell drops the backslash before any character that is not a
// letter or a digit: `Name\ \[XYZ\]` is "Name [XYZ]". A backslash before a
// letter or digit stays, as a separator.
func unescapeShell(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		if rs[i] == '\\' && i+1 < len(rs) && !unicode.IsLetter(rs[i+1]) && !unicode.IsDigit(rs[i+1]) {
			i++
		}
		b.WriteRune(rs[i])
	}
	return b.String()
}

// smallWords stay lower case inside a title.
var smallWords = map[string]bool{"a": true, "an": true, "the": true, "and": true, "or": true, "of": true,
	"in": true, "on": true, "at": true, "to": true, "for": true, "by": true}

// titleCase capitalises each word written all in lower case, except small
// words after the first. A word with a capital already ("macOS", "S.W.A.T")
// is left as it is.
func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if w != strings.ToLower(w) || i > 0 && smallWords[w] {
			continue
		}
		rs := []rune(w)
		for j, c := range rs {
			if unicode.IsLetter(c) {
				rs[j] = unicode.ToUpper(c)
				break
			}
		}
		words[i] = string(rs)
	}
	return strings.Join(words, " ")
}

func cutRunes(s string, n int) string {
	if rs := []rune(s); len(rs) > n {
		return strings.TrimSpace(string(rs[:n]))
	}
	return s
}
