package rutorrent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/release"
)

const maxFile = 64 << 20

// Feed is one feed in the RSS plugin's list.
type Feed struct {
	Hash, Name, URL string
	Enabled         bool
}

// Filter is one RSS filter. FeedHash is empty when the filter applies to every feed.
type Filter struct {
	Name, Pattern, Exclude, FeedHash, Label, Directory string
	Enabled, Start                                     bool
	TitleCheck, DescCheck, LinkCheck                   bool
	Interval                                           int
}

// Past is one item the plugin has already handled. Hash is the torrent's
// info-hash in lower case, or "" when the plugin kept none.
type Past struct {
	Link, Hash string
	At         int64
}

// RSS is everything read from the plugin's cache.
type RSS struct {
	Feeds   []Feed
	Filters []Filter
	History []Past
}

var hex40 = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// ReadRSS reads <dir>/rss/cache/{info,filters,history}. A missing info or
// filters file is an error that wraps os.ErrNotExist; a missing history is not.
func ReadRSS(settingsDir string) (RSS, error) {
	cache := filepath.Join(settingsDir, "rss", "cache")
	var out RSS

	info, err := readList(filepath.Join(cache, "info"), "rRSSMetaList")
	if err != nil {
		return RSS{}, err
	}
	for i, k := range info.Keys {
		h, _ := k.(string)
		e, ok := info.Values[i].(*Array)
		if !ok {
			continue
		}
		f := Feed{Hash: h}
		f.Name, _ = str(e, "label")
		f.URL, _ = str(e, "url")
		f.Enabled = flag(e, "enabled")
		out.Feeds = append(out.Feeds, f)
	}

	fl, err := readList(filepath.Join(cache, "filters"), "rRSSFilterList")
	if err != nil {
		return RSS{}, err
	}
	for _, v := range fl.Values {
		o, ok := v.(*Object)
		if !ok {
			continue
		}
		p := o.Props
		f := Filter{Enabled: flag(p, "enabled"), Start: flag(p, "start"),
			TitleCheck: flag(p, "titleCheck"), DescCheck: flag(p, "descCheck"), LinkCheck: flag(p, "linkCheck")}
		f.Name, _ = str(p, "name")
		f.Pattern, _ = str(p, "pattern")
		f.Exclude, _ = str(p, "exclude")
		f.FeedHash, _ = str(p, "rssHash")
		f.Label, _ = str(p, "label")
		f.Directory, _ = str(p, "directory")
		f.Interval = int(number(p, "interval"))
		out.Filters = append(out.Filters, f)
	}

	hist, err := readList(filepath.Join(cache, "history"), "rRSSHistory")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return RSS{}, err
	}
	for i, k := range hist.Keys {
		link, ok := k.(string)
		e, isArr := hist.Values[i].(*Array)
		if !ok || !isArr {
			continue
		}
		p := Past{Link: link, At: number(e, "time")}
		if h, _ := str(e, "hash"); hex40.MatchString(h) {
			p.Hash = strings.ToLower(h)
		}
		out.History = append(out.History, p)
	}
	return out, nil
}

// readList reads a plugin file and returns the array held in its "lst" property.
func readList(path, class string) (*Array, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("rutorrent: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, fmt.Errorf("rutorrent: %w", err)
	}
	if len(data) > maxFile {
		return nil, fmt.Errorf("rutorrent: %s is over 64 MiB", filepath.Base(path))
	}
	v, err := Unserialize(data)
	if err != nil {
		return nil, fmt.Errorf("rutorrent: %s: %w", filepath.Base(path), err)
	}
	o, ok := v.(*Object)
	if !ok || o.Class != class {
		return nil, fmt.Errorf("rutorrent: %s is not a %s", filepath.Base(path), class)
	}
	lst, _ := o.Props.Get("lst")
	a, ok := lst.(*Array)
	if !ok {
		return nil, fmt.Errorf("rutorrent: %s has no list", filepath.Base(path))
	}
	return a, nil
}

func str(a *Array, key string) (string, bool) {
	v, ok := a.Get(key)
	if !ok {
		return "", false
	}
	switch x := v.(type) {
	case string:
		return x, true
	case int64:
		return strconv.FormatInt(x, 10), true
	}
	return "", false
}

func number(a *Array, key string) int64 {
	v, _ := a.Get(key)
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	}
	return 0
}

// flag reads a boolean the plugin may have stored as a bool, an int or "1"/"0".
func flag(a *Array, key string) bool {
	v, _ := a.Get(key)
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		x = strings.TrimSpace(x)
		return x != "" && x != "0"
	}
	return false
}

// Converted is one filter turned into a show, or the reason it could not be.
type Converted struct {
	Name string
	Show *follow.Show // nil when the filter can't be read confidently
	Why  string       // a plain sentence, set when Show is nil
}

// Convert turns a filter into a show. A pattern whose words open the title
// (/^paradise.*/i, /^love.island/i) matches with mode "starts", so "Paradise"
// never takes "Death in Paradise" or "The Paradise", as in ruTorrent. Any
// other pattern (unanchored, beginning "^.*", or with ".*" between its words)
// matches with mode "contains", as every import did before.
func Convert(f Filter) Converted {
	byHand := func(format string, a ...any) Converted {
		return Converted{Name: f.Name, Why: fmt.Sprintf(format, a...)}
	}
	switch {
	case strings.TrimSpace(f.Exclude) != "":
		return byHand(`It excludes "%s", which has no plain equivalent.`, f.Exclude)
	case f.DescCheck:
		return byHand("It also looks in the description, which has no plain equivalent.")
	case f.LinkCheck:
		return byHand("It also looks in the link, which has no plain equivalent.")
	case !f.TitleCheck:
		return byHand("It doesn't look at the title, which has no plain equivalent.")
	}
	words, quality, anchored, bad := parsePattern(f.Pattern)
	if bad != "" {
		return byHand("%s", bad)
	}
	mode := "contains"
	if anchored {
		mode = "starts"
	}
	// A ruTorrent filter took whatever matched, but every follow it was used
	// for was a show's: an imported follow takes episodes only.
	s := follow.Show{
		Kind:    follow.KindEpisodes,
		Match:   follow.Match{Mode: mode, Words: words},
		Copies:  "best",
		Quality: quality,
		Extras:  release.Extras{HDR: true},
		Wait:    21600,
		From:    "next",
		Later:   "ignore",
		Label:   f.Label,
	}
	if err := s.Validate(); err != nil {
		return byHand("%s", err.Error())
	}
	return Converted{Name: f.Name, Show: &s}
}

var resWord = regexp.MustCompile(`^\d{3,4}p$`)

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '-'
}

// parsePattern reads /^.*word.*word.*(1080|2160)p.*$/i. anchored says the
// words must open the title: the pattern begins with "^" not followed by
// ".*", and no ".*" comes between two of its words. On failure the last result is a plain sentence.
func parsePattern(p string) (words, quality []string, anchored bool, why string) {
	words, quality, anchored, why = readPattern(p)
	if why != "" {
		return nil, nil, false, why
	}
	return words, quality, anchored, ""
}

func readPattern(p string) (words, quality []string, anchored bool, why string) {
	unsupported := func(tok string) ([]string, []string, bool, string) {
		return nil, nil, false, fmt.Sprintf(`Its pattern uses "%s", which has no plain equivalent.`, tok)
	}
	p = strings.TrimSpace(p)
	switch {
	case p == "":
		return nil, nil, false, "It has no pattern to read."
	case !strings.HasPrefix(p, "/"):
		return nil, nil, false, "Its pattern isn't written between slashes."
	case !strings.HasSuffix(p, "/i"):
		return nil, nil, false, "Its pattern is case sensitive or has other flags, which has no plain equivalent."
	}
	body := []rune(p[1 : len(p)-2])
	rest := func(i int) string { return string(body[i:]) }
	i := 0
	if rest(i) == "" {
		return nil, nil, false, "It has no pattern to read."
	}
	if strings.HasPrefix(rest(i), "^") {
		i++
		anchored = true
		if strings.HasPrefix(rest(i), ".*") {
			i += 2
			anchored = false
		}
	}
	var raw []string
	var res []string
	lastSep := ""
	for {
		r := rest(i)
		if (r == "" || r == "$") && (lastSep == "" || lastSep == ".*") && len(raw) > 0 {
			break
		}
		if strings.HasPrefix(r, "(") {
			end := strings.IndexByte(r, ')')
			if end < 0 {
				return unsupported(r)
			}
			group := r[:end+1]
			if !strings.HasPrefix(r[end+1:], "p") {
				return unsupported(group)
			}
			for _, n := range strings.Split(group[1:end], "|") {
				if n != "720" && n != "1080" && n != "2160" {
					return unsupported(group)
				}
				res = append(res, n+"p")
			}
			i += end + 2
			break
		}
		j := i
		for j < len(body) && isWordRune(body[j]) {
			j++
		}
		if j == i {
			return unsupported(token(r))
		}
		w := string(body[i:j])
		i = j
		if resWord.MatchString(w) {
			if w != "720p" && w != "1080p" && w != "2160p" {
				return unsupported(w)
			}
			res = append(res, w)
			break
		}
		if len(strings.Fields(release.NormalizeTitle(w))) == 0 {
			return unsupported(w)
		}
		if len(raw) > 0 && lastSep == ".*" {
			// /^a.*b/ lets anything come between the words, which a
			// "starts" match does not: such a filter stays "contains".
			anchored = false
		}
		raw = append(raw, w)
		switch r = rest(i); {
		case strings.HasPrefix(r, ".*"):
			lastSep = ".*"
			i += 2
		case strings.HasPrefix(r, `\.`):
			lastSep = `\.`
			i += 2
		case strings.HasPrefix(r, "."):
			lastSep = "."
			i++
		case strings.HasPrefix(r, " "):
			lastSep = " "
			i++
		case r == "" || r == "$":
			lastSep = ""
		default:
			return unsupported(token(r))
		}
	}
	if len(raw) == 0 {
		return nil, nil, false, "Its pattern has no words in it to look for."
	}
	if t := rest(i); t != "" && t != "$" && t != ".*" && t != ".*$" {
		return unsupported(token(t))
	}
	for _, w := range raw {
		words = append(words, strings.Fields(release.NormalizeTitle(w))...)
	}
	for _, q := range []string{"2160p", "1080p", "720p"} {
		for _, r := range res {
			if r == q {
				quality = append(quality, q)
				break
			}
		}
	}
	return words, quality, anchored, ""
}

// token is the first piece of pattern syntax in s, for the sentence that
// tells the user what could not be read: an escape with its quantifier, a
// group or class, or one character.
func token(s string) string {
	rs := []rune(s)
	n := 1
	switch rs[0] {
	case '\\':
		n = min(2, len(rs))
	case '(':
		if e := strings.IndexByte(s, ')'); e >= 0 {
			return s[:e+1]
		}
	case '[':
		if e := strings.IndexByte(s, ']'); e >= 0 {
			return s[:e+1]
		}
	}
	tok := string(rs[:n])
	if n < len(rs) && rs[n] == '{' {
		if e := strings.IndexByte(s[len(tok):], '}'); e >= 0 {
			return tok + s[len(tok):len(tok)+e+1]
		}
	}
	return tok
}
