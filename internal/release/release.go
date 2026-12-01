// Package release reads a tracker's feed title as a release (show, season,
// episode, quality) and scores it. The rules are ported from the owner's
// media_parser.py and duplicate_resolver.py, without their file-size,
// disc-dump, ENGSUB or container terms: a feed item has no trustworthy size.
package release

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Release is one feed item read as a release.
type Release struct {
	Title      string // display title: "The Lowdown (2025)", "Paramedics (AU)"
	Key        string // NormalizeTitle(Title): "the lowdown 2025", "paramedics au"
	Season     int    // -1 when absent
	Episode    int    // -1 when absent
	EpisodeEnd int    // last episode of a multi-episode file, else == Episode
	AirDate    string // "2026-11-25" for dated shows, else ""
	Pack       bool   // a whole season
	Resolution string // "2160p", "1080p", "720p", "480p", "" (unknown)
	HDR        string // "DV.HDR", "HDR", "DV", "SDR"
	Remux      bool
	Repack     bool
	Format     string // "BluRay", "WEB-DL", "WEBRip", "HDTV", ""
	Source     string // "AMZN", "NF", …
	Surround   bool   // 5.1 or better, or Atmos
	Name       string // the release name the fields were read from
	Film       bool   // not an episode, but film-shaped: a year and/or a resolution or source tag
	Year       string // a film's year, "" when it has none or is not a film
	whole      string // a film's normalised full title when the series key is only part of it
	// partial is set when a season marker was found but names less or more
	// than one whole season (a range, a part, the extras): not a pack.
	partial bool
}

// Kind says what one copy of this release is a copy of: "episode" (an
// episode, a dated episode or a season pack), "film" (anything else whose name
// carries a year and/or a resolution or source tag), "other" (an app, a book,
// music: any other release) or "" when the title names nothing.
func (r Release) Kind() string {
	switch {
	case r.Key == "":
		return ""
	case r.EpisodeKey() != "":
		return "episode"
	case r.Film:
		return "film"
	}
	return "other"
}

// Unit names the thing one copy of is enough: the episode key for an episode,
// "<Key>|film" for a film (Key holds its title and year; "<Key>|film <full
// title>" when a tracker lists it under a series name), and
// "<Key>|release <name and version>" for anything else (see core), so each
// distinct release is its own unit and its copies are one. For a release with
// no head the part before "|" is the key Named gives; otherwise it is always
// the series key. It is "" when the title names nothing.
func (r Release) Unit() string {
	switch r.Kind() {
	case "episode":
		return r.EpisodeKey()
	case "film":
		if r.whole != "" {
			return r.Key + "|film " + r.whole
		}
		return r.Key + "|film"
	case "other":
		// A release with no head (an app, a book) has its whole name as its
		// key; its unit is filed under the name it is followed by instead,
		// so the group in that key does not split one version in two.
		key := r.Key
		if r.Title == r.Name {
			if _, k := r.Named(); k != "" {
				key = k
			}
		}
		n := r.core()
		if n == "" {
			n = key
		}
		return key + "|release " + n
	}
	return ""
}

// notCore are words that say who packed a release or for what, not which
// release it is: platforms and formats (as rePlatform), and repack tags.
var notCore = map[string]bool{
	"macos": true, "mac": true, "osx": true, "windows": true, "win": true, "win32": true, "win64": true,
	"x64": true, "x86": true, "arm64": true, "linux": true, "android": true, "ios": true,
	"multilingual": true, "retail": true, "portable": true, "incl": true, "keygen": true,
	"epub": true, "mobi": true, "azw3": true, "pdf": true, "flac": true, "mp3": true, "aac": true,
	"repack": true, "proper": true, "rerip": true, "internal": true,
}

// core is the normalised name and version that tell one release of a thing
// from another: "odyssey reader v3 1 2" for both
// "Odyssey.Reader.v3.1.2.macOS-GRP" and "Odyssey.Reader.v3.1.2.REPACK.Windows-OTHER".
// The scene group is left out, and after the name (where Named cuts it) so
// are the platform and format words, and REPACK, PROPER, RERIP, INTERNAL and
// a REAL before them. The name itself keeps every word: "Linux.Distro.24.04.x64"
// is "linux distro 24 04".
func (r Release) core() string {
	raw, _ := sceneRaw(r.Name)
	raw = strings.TrimRight(raw, ". ")
	cut := nameCut(raw)
	if NormalizeTitle(raw[:cut]) == "" {
		cut = 0
	}
	out := strings.Fields(NormalizeTitle(raw[:cut]))
	words := strings.Fields(NormalizeTitle(raw[cut:]))
	for i, w := range words {
		switch {
		case notCore[w]:
		case w == "real" && i+1 < len(words) && (words[i+1] == "proper" || words[i+1] == "repack"):
		default:
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// sceneRaw is a name without the scene group after its last dot, and whether
// it is a scene name (dots, no spaces).
func sceneRaw(name string) (string, bool) {
	raw := strings.TrimRight(name, ". ")
	scene := strings.Contains(raw, ".") && !strings.Contains(raw, " ")
	if scene {
		if i := strings.LastIndex(raw, "."); i >= 0 {
			raw = raw[:i] + reGroupSuffix.ReplaceAllString(raw[i:], "")
		}
	}
	return raw, scene
}

// nameCut is where the name of an app or a book ends in raw: before its
// version or its first platform or format word, never at the start.
func nameCut(raw string) int {
	cut := len(raw)
	for _, re := range []*regexp.Regexp{reVersion, rePlatform} {
		for _, loc := range re.FindAllStringIndex(raw, -1) {
			if loc[0] > 0 {
				cut = min(cut, loc[0])
				break
			}
		}
	}
	return cut
}

// IsEpisodeUnit reports whether a unit key (Unit) is an episode's.
func IsEpisodeUnit(unit string) bool {
	i := strings.LastIndexByte(unit, '|')
	if i < 0 {
		return false
	}
	rest := unit[i+1:]
	return rest != "" && rest != "film" && !strings.HasPrefix(rest, "film ") && !strings.HasPrefix(rest, "release ")
}

var reVersion = regexp.MustCompile(`(?i)(?:^|[.\s_-])(v\d+(?:\.\d+)*|\d+(?:\.\d+){1,3})(?:[.\s_-]|$)`)

// Version is the version-like part of the release name ("v3.1.2", "2.4.1"),
// "" when there is none. It labels releases that are neither episodes nor
// films.
func (r Release) Version() string {
	if m := reVersion.FindStringSubmatch(r.Name); m != nil {
		return m[1]
	}
	return ""
}

// rePlatform is a word that starts the technical part of an app's or a
// book's name: "Odyssey.Reader.macOS-GRP", "Kettle.Drum.Guide.EPUB".
var rePlatform = regexp.MustCompile(`(?i)(?:^|[.\s_-])(?:macos|mac|osx|windows|win|win32|win64|x64|x86|arm64|linux|android|ios|multilingual|retail|portable|incl|keygen|epub|mobi|azw3|pdf|flac|mp3|aac)(?:[.\s_-]|$)`)

// reGroupSuffix is a scene group after the last dot: "…macOS-GRP".
var reGroupSuffix = regexp.MustCompile(`-[A-Za-z0-9]+$`)

// Named is the name to follow this release by and the series key it would be
// filed under. For an episode, a film or a name with a head that is Title and
// Key. A release of any other kind with no head (an app, a book) has its whole
// name as its key, so it is cut before its version or platform and its group,
// "Odyssey.Reader.v3.1.2.macOS-GRP" naming "Odyssey Reader".
func (r Release) Named() (title, key string) {
	if r.Kind() != "other" || r.Title != r.Name {
		return r.Title, r.Key
	}
	raw, scene := sceneRaw(r.Name)
	t := displayTitle(raw[:nameCut(raw)], scene)
	if NormalizeTitle(t) == "" {
		return r.Title, r.Key
	}
	return t, NormalizeTitle(t)
}

// EpisodeKey names the episode this release is a copy of: "<Key>|s02e08",
// "<Key>|2026-11-25", or "<Key>|s02" for a season pack. It is "" for anything
// that is not an episode or a pack. A multi-episode file is keyed by its first
// episode.
func (r Release) EpisodeKey() string {
	switch {
	case r.Key == "":
		return ""
	case r.Pack && r.Season >= 0:
		return fmt.Sprintf("%s|s%02d", r.Key, r.Season)
	case r.Season >= 0 && r.Episode >= 0:
		return fmt.Sprintf("%s|s%02de%02d", r.Key, r.Season, r.Episode)
	case r.AirDate != "":
		return r.Key + "|" + r.AirDate
	}
	return ""
}

// reSeasonRun is what, right after a season number, makes the marker a run
// of seasons: "S01-S05", "S01-05", "S01.S02", "Season.1-3", "Season 1 & 2",
// "Season 1 to 3". A resolution after a hyphen ("S02-2160p") is not one.
var reSeasonRun = regexp.MustCompile(`(?i)^[.\s_]?(?:[-–~&+]|and|to)[.\s_]?(?:S|Seasons?[.\s_]?)?\d{1,3}(?:[^\dpi]|$)|^[.\s_]S\d{1,4}(?:[.\s_-]|$)`)

// WholeSeason reports whether after, the text that follows a season marker's
// number ("S02" or "Season 2"), leaves the marker naming one whole season.
// It is the one rule for what a season pack is: the parser sets Pack only
// when it holds, and everything that asks whether a torrent or an item is a
// season pack reads Pack.
//
// It is a shape test, not a list of bad words: after the number there may be
// no further season number, and every word must be one the parser knows as
// technical (resolution, source, format, codec, audio, HDR, language,
// COMPLETE, REPACK/PROPER, a year, a bare number) or the scene group at the
// end. "Part 1", "Extras", "Reunion", "Soundtrack", "Subs" or any word it
// doesn't know make it no pack.
func WholeSeason(after string) bool {
	if reSeasonRun.MatchString(after) {
		return false
	}
	// A tracker's tag or a reposter's suffix after the group: "[eztv.re]",
	// ".[TGx]", "-xpost".
	after = reTrackerTail.ReplaceAllString(after, "")
	toks := tokens(after)
	tech := false // a technical word has been read
	for i, t := range toks {
		t = strings.Trim(t, "-")
		lower := strings.ToLower(t)
		// An episode range ("01-06"), an episode's number right after the
		// marker ("S02.2") or a disc's number ("DVD.1") names part of the season.
		if reNumRange.MatchString(t) || i == 0 && reShortNum.MatchString(t) {
			return false
		}
		if i > 0 && discWords[strings.ToLower(strings.Trim(toks[i-1], "-"))] && reLeadDigits.MatchString(t) {
			return false
		}
		if i == len(toks)-1 {
			// The group: "264-GRP", "WEB-DL-GRP", or the whole token "-GRP".
			if strings.HasPrefix(toks[i], "-") {
				continue
			}
			if j := strings.LastIndexByte(t, '-'); j > 0 && !techWord(t) {
				t = t[:j]
				lower = strings.ToLower(t)
			} else if j < 0 && tech && !techWord(t) && !partWords[lower] {
				// A group after a space or a dot, with no hyphen: "H.264 GRP",
				// "AAC.MVGroup", "(… 5.1 Silence)".
				continue
			}
		}
		if t == "" || techWord(t) {
			if t != "" && !reBareNum.MatchString(t) {
				tech = true
			}
			continue
		}
		// A service the parser reads from its place before WEB-DL ("NBLA").
		if i+1 < len(toks) && reSource.MatchString(t) && !notSource[strings.ToUpper(t)] {
			switch strings.ToLower(strings.SplitN(toks[i+1], "-", 2)[0]) {
			case "web", "webrip", "webdl":
				tech = true
				continue
			}
		}
		return false
	}
	return true
}

var (
	reTrackerTail = regexp.MustCompile(`(?i)(?:[.\s_]*\[[a-z0-9.]+\]|-(?:xpost|obfuscated|rp|postbot))+$`)
	reNumRange    = regexp.MustCompile(`^\d+-\d+$`)
	reBareNum     = regexp.MustCompile(`^\d+$`)
	reShortNum    = regexp.MustCompile(`^\d{1,3}$`) // right after the marker: an episode's number
	reLeadDigits  = regexp.MustCompile(`^\d`)
	// discWords before a number make it a disc's number: "DVD.1", "BD.2".
	discWords = map[string]bool{"dvd": true, "bd": true, "disc": true, "disk": true, "cd": true}
	// partWords name a part of a season, or something else, never a group.
	partWords = map[string]bool{}
)

func init() {
	for _, w := range strings.Fields(`part pt vol volume disc disk extra extras special specials bonus featurette
		featurettes reunion behind scenes soundtrack ost sample samples subs subpack trailer trailers`) {
		partWords[w] = true
	}
}

// techWords are the words a whole season's pack name may carry after its
// season marker.
var techWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`web web-dl webdl dl webrip web-rip bluray blu-ray bdrip brrip bdremux remux bd
		uhd hdtv pdtv sdtv dvdrip dvd hdrip hdr dv dovi sdr hlg hybrid dolby vision proper real rerip
		internal complete extended uncut dubbed subbed multi dual nordic eng ger fre ita spa jpn kor rus
		h ma hd hra es mkv mp4 avc hevc av1 vp9 xvid divx mpeg2 hi10p
		hfr hq remastered remaster uncensored unrated multisubs multi-subs msubs esub esubs engsub engsubs
		vostfr subfrench ws hc pal ntsc dvdr upscaled dc imax open matte readnfo convert audio
		english hindi french german spanish italian japanese korean tamil telugu
		amazon netflix disney disney+ hulu iplayer ip abciview iview britbox viaplay u-next amc amc+ max hmax
		peacock paramount paramount+ appletv appletv+ crave stan tubi roku itvx bbc sky nowtv hbo showtime starz`) {
		m[w] = true
	}
	for w := range notSource {
		m[strings.ToLower(w)] = true
	}
	for w := range knownSource {
		m[strings.ToLower(w)] = true
	}
	for w := range countryTags {
		m[strings.ToLower(w)] = true
	}
	return m
}()

var reTechWord = regexp.MustCompile(`(?i)^(?:\d+|x26[45]|h26[45]|\d+bit|\d{3,4}p|\d+ch|\d+fps|v\d+|dvd[59]|cmv\d+|repack\d?|hdr10(?:\+|plus|p)?|(?:aac|ac3|eac3|dd\+?|ddpa?|dts(?:-hd|-x|-es)?|truehd|atmos|flac|opus|lpcm|pcm|ma)[\d.+]*)$`)

func techWord(t string) bool {
	if techWords[strings.ToLower(t)] || reTechWord.MatchString(t) || reRes.MatchString(t) {
		return true
	}
	// Joined technical words: "x264-Hi10p", "DTS-HD-MA".
	parts := strings.Split(t, "-")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || !(techWords[strings.ToLower(p)] || reTechWord.MatchString(p) || reRes.MatchString(p)) {
			return false
		}
	}
	return true
}

var (
	// A second episode may follow directly (S01E01E02) or after a hyphen
	// (S01E01-E02, S01E01-02).
	reSE     = regexp.MustCompile(`(?i)(?:^|[.\s_-])S(\d{1,4})[.\s]?E(\d{1,4})(?:-?E(\d{1,4})|-(\d{1,4}))?(?:[.\s_-]|$)`)
	reSeason = regexp.MustCompile(`(?i)(?:^|[.\s_])(?:S(\d{1,4})|Season[.\s_]?(\d{1,4})|Series[.\s_]?(\d{1,2}))(?:[.\s_-]|$)`)
	// "Bnz.Business.Breakfast.S2026.11.26": a date with an S before the year.
	reSDate   = regexp.MustCompile(`(?i)(?:^|[.\-_ ])S((?:19|20)\d{2})[.\-_](0[1-9]|1[0-2])[.\-_](0[1-9]|[12]\d|3[01])(?:[.\-_ )]|$)`)
	reDate    = regexp.MustCompile(`(?:^|[.\-_ (])((?:19|20)\d{2})[.\-_ ](0[1-9]|1[0-2])[.\-_ ](0[1-9]|[12]\d|3[01])(?:[.\-_ )]|$)`)
	reRes     = regexp.MustCompile(`(?i)^(2160p|1080[pi]|720p|480p|540p|576p|360p|4k)$`)
	reSurr    = regexp.MustCompile(`(?i)(?:^|[^0-9])[5-9]\.1(?:[^0-9]|$)|atmos|ddpa\d`)
	reSource  = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,5}$`)
	reTrimSep = regexp.MustCompile(`^[\s.\-_]+|[\s.\-_]+$`)
)

// Source services the Python knows, matched anywhere in the metadata.
var knownSource = map[string]bool{
	"AMZN": true, "NF": true, "ATVP": true, "HMAX": true, "DSNP": true, "PCOK": true,
	"IT": true, "MA": true, "ALL4": true, "IP": true, "MY5": true, "DRPO": true,
	"VMX": true, "CRAV": true, "STAN": true, "BCORE": true, "HBO": true,
	"PMTP": true, "SHO": true, "ROKU": true,
}

// Tokens that sit before WEB-DL but are not a service.
var notSource = map[string]bool{
	"UHD": true, "HDR": true, "DV": true, "HDR10": true, "REPACK": true, "PROPER": true,
	"DUBBED": true, "HYBRID": true, "INTERNAL": true, "EXTENDED": true, "UNCUT": true,
	"MULTI": true, "DUTCH": true, "FLEMISH": true, "GERMAN": true, "FRENCH": true,
	"ITALIAN": true, "SPANISH": true, "SWEDISH": true, "DANISH": true, "NORWEGIAN": true,
	"FINNISH": true, "POLISH": true, "SUBBED": true, "COMPLETE": true, "DOVI": true,
	"SDR": true, "iNTERNAL": true,
}

var countryTags = map[string]bool{
	"US": true, "UK": true, "AU": true, "NZ": true, "CA": true,
}

// MaxNameBytes is the longest name Parse reads. No release name is near this
// long, and a name comes from whoever uploaded it; a longer one is no release.
const MaxNameBytes = 1024

// Parse reads a feed title. The last top-level `[ … ]` block is the scene
// release name and is parsed; with no brackets the whole title is the name.
// When the name is not scene-form (it has spaces, as an anime release does) the
// head of the feed title gives the show, season and episode and the name and
// the `[ MKV | H.264 | … ]` tag block give the quality.
func Parse(feedTitle string) Release {
	feedTitle = strings.TrimSpace(feedTitle)
	if len(feedTitle) > MaxNameBytes {
		return Release{Season: -1, Episode: -1, EpisodeEnd: -1, HDR: "SDR", Name: feedTitle}
	}
	groups := bracketGroups(feedTitle)
	name, tags := feedTitle, ""
	head := feedTitle
	if len(groups) > 0 {
		name = groups[len(groups)-1]
		for _, g := range groups {
			if strings.Contains(g, " | ") {
				tags = g
			}
		}
		if i := strings.Index(feedTitle, " [ "); i >= 0 {
			head = strings.TrimSpace(feedTitle[:i])
		} else if i := strings.Index(feedTitle, " ["); i >= 0 {
			head = strings.TrimSpace(feedTitle[:i])
		}
	}

	r := Release{Season: -1, Episode: -1, EpisodeEnd: -1, HDR: "SDR", Name: name}
	meta := ""
	found := false
	if !strings.ContainsAny(name, " \t") {
		meta, found = r.readMarker(name, true)
	}
	if !found {
		r.Name = name
		meta, found = r.readMarker(head, false)
		meta += " " + name // the name's own quality words, e.g. "(480p)"
		if !found {
			r.Title = head
		}
	}
	// The tracker's head form, "<Show> - <marker> [ … ] [ release name ]", is
	// the same for every copy of an episode while release names differ by
	// group, so the series identity comes from the head.
	if len(groups) > 0 {
		if title, marker, ok := splitHead(head); ok {
			r.Title = title
			if marker != "" {
				m := Release{Season: -1, Episode: -1, EpisodeEnd: -1}
				if _, ok := m.readMarker(marker, false); ok {
					r.Season, r.Episode, r.EpisodeEnd = m.Season, m.Episode, m.EpisodeEnd
					r.AirDate, r.Pack = m.AirDate, m.Pack
					if m.partial || r.partial {
						// Either the head or the name says it is not one
						// whole season.
						r.Pack, r.Season, r.partial = false, -1, true
					}
				}
			}
		}
	}
	if !found {
		// Not an episode. The series stays what the head names ("Channel 4
		// Documentaries" of "Channel 4 Documentaries - The Plot"); the whole
		// head is the thing itself.
		whole := r.Title
		if len(groups) > 0 {
			whole = displayTitle(head, false)
			if r.Title == head {
				r.Title = whole // "Name 2026" reads "Name (2026)"; the key is the same
			}
		}
		if title, year, ok := filmShape(name); ok {
			r.Film, r.Year = true, year
			if len(groups) == 0 {
				r.Title, whole = title, title
			} else if year != "" && !strings.HasSuffix(" "+NormalizeTitle(whole), " "+year) {
				// copies listed with and without the year agree
				if whole == r.Title {
					r.Title += " (" + year + ")"
				}
				whole += " (" + year + ")"
			}
		}
		if w := NormalizeTitle(whole); w != NormalizeTitle(r.Title) {
			r.whole = w
		}
	}
	r.Key = NormalizeTitle(r.Title)
	r.readQuality(meta, tags, !found || strings.ContainsAny(name, " \t"))
	return r
}

// filmTags are the tokens that make a release name film-shaped. Words that are
// also ordinary words in an app's name (WEB, HDR, DV) are left out.
var filmTags = map[string]bool{
	"uhd": true, "bluray": true, "blu-ray": true, "bdrip": true, "brrip": true, "web-dl": true, "webdl": true,
	"webrip": true, "hdtv": true, "dvdrip": true, "hdrip": true, "remux": true, "x264": true, "x265": true,
	"h264": true, "h265": true, "hevc": true, "xvid": true,
}

// filmShape reads a release name with no episode marker as a film: the title
// is what comes before the first resolution or source tag, without a year at
// its end, which becomes the year. With no tag, a name ending in a year (after
// the group) is a film too. ok is false for anything else.
func filmShape(name string) (title, year string, ok bool) {
	toks := tokens(name)
	if len(toks) == 0 {
		return "", "", false
	}
	bare := func(t string) string { // "2026-GRP" -> "2026", "x265-GRP" -> "x265"
		if i := strings.LastIndexByte(t, '-'); i > 0 && !strings.EqualFold(t[i+1:], "dl") && !strings.EqualFold(t[i+1:], "ray") {
			return t[:i]
		}
		return t
	}
	isTag := func(t string) bool {
		for _, x := range []string{t, bare(t)} {
			if reRes.MatchString(x) || filmTags[strings.ToLower(x)] {
				return true
			}
		}
		return false
	}
	q := -1
	for i := 1; i < len(toks); i++ {
		if isTag(toks[i]) {
			q = i
			break
		}
	}
	before := toks
	if q >= 0 {
		before = toks[:q]
	} else {
		last := len(toks) - 1
		if last < 1 || !isYear(bare(toks[last])) {
			return "", "", false
		}
		before = append(append([]string{}, toks[:last]...), bare(toks[last]))
	}
	end := len(before)
	for i := len(before) - 1; i >= 1; i-- {
		if isYear(before[i]) {
			year, end = before[i], i
			break
		}
	}
	raw := strings.Join(before[:end], ".")
	if year != "" {
		raw += "." + year
	}
	return displayTitle(raw, true), year, true
}

var reHeadMarker = regexp.MustCompile(`(?i)^(?:S\d{1,4}\s?E\d|S\d{1,4}$|Season\s?\d|(?:19|20)\d{2}[.\-_ ]\d{2}[.\-_ ]\d{2})`)

// splitHead reads a feed title's head, "Show - marker - …". The show is what
// comes before the first " - " segment that is an SxxEyy, Season N or date
// marker; with no such segment (the marker is an episode title) it is the text
// before the first " - ". ok is false when the head has no " - " at all.
func splitHead(head string) (title, marker string, ok bool) {
	segs := strings.Split(head, " - ")
	if len(segs) < 2 {
		return "", "", false
	}
	for i := 1; i < len(segs); i++ {
		if reHeadMarker.MatchString(strings.TrimSpace(segs[i])) {
			// The marker keeps what follows it ("Season 2 - Extras"), so a
			// pack is read the same from the head as from the name.
			return displayTitle(strings.Join(segs[:i], " - "), false), strings.TrimSpace(strings.Join(segs[i:], " - ")), true
		}
	}
	return displayTitle(segs[0], false), "", true
}

// readMarker finds the season/episode or air date marker in s, sets the title,
// season, episode, date and pack fields, and returns what follows the marker.
func (r *Release) readMarker(s string, scene bool) (rest string, ok bool) {
	var start, end int
	switch {
	case reSE.MatchString(s):
		m := reSE.FindStringSubmatchIndex(s)
		start, end = m[2]-1, m[1]
		r.Season = atoi(s[m[2]:m[3]])
		r.Episode = atoi(s[m[4]:m[5]])
		r.EpisodeEnd = r.Episode
		for _, g := range []int{6, 8} {
			if m[g] >= 0 {
				r.EpisodeEnd = atoi(s[m[g]:m[g+1]])
			}
		}
	case reDate.MatchString(s) || reSDate.MatchString(s):
		m := reDate.FindStringSubmatchIndex(s)
		if m == nil {
			m = reSDate.FindStringSubmatchIndex(s)
		}
		start = m[2]
		if start > 0 && (s[start-1] == 'S' || s[start-1] == 's') {
			start-- // the S of S2026.11.26
		}
		r.AirDate = s[m[2]:m[3]] + "-" + s[m[4]:m[5]] + "-" + s[m[6]:m[7]]
		end = m[7]
	case reSeason.MatchString(s):
		m := reSeason.FindStringSubmatchIndex(s)
		numEnd := m[1]
		for _, g := range []int{2, 4, 6} {
			if m[g] >= 0 {
				r.Season = atoi(s[m[g]:m[g+1]])
				numEnd = m[g+1]
			}
		}
		start = m[0]
		if strings.ContainsRune(".-_ \t", rune(s[start])) {
			start++ // the separator the pattern consumed before the word
		}
		end = m[1]
		r.Pack = true
		if !WholeSeason(s[numEnd:]) {
			r.Pack, r.Season, r.partial = false, -1, true
		}
	default:
		return "", false
	}
	r.Title = displayTitle(s[:start], scene)
	return s[end:], true
}

func (r *Release) readQuality(meta, tags string, fromTags bool) {
	toks := tokens(meta)
	var tagToks []string
	if fromTags && tags != "" {
		for _, t := range strings.Split(tags, "|") {
			tagToks = append(tagToks, strings.TrimSpace(t))
		}
	}
	all := append(append([]string{}, toks...), tagToks...)

	lower := make([]string, len(all))
	for i, t := range all {
		lower[i] = strings.ToLower(t)
	}
	has := func(w ...string) bool {
		for _, l := range lower {
			for _, x := range w {
				if l == x {
					return true
				}
			}
		}
		return false
	}

	// Resolution: the first explicit one; UHD alone means 2160p; "SD" in the
	// tag block means 480p.
	for _, t := range all {
		if reRes.MatchString(t) {
			r.Resolution = normRes(t)
			break
		}
	}
	if r.Resolution == "" && has("uhd") {
		r.Resolution = "2160p"
	}
	if r.Resolution == "" && tags != "" && strings.Contains("|"+strings.ReplaceAll(tags, " ", "")+"|", "|SD|") {
		r.Resolution = "480p" // the tag block says SD
	}

	r.Remux = has("remux")
	for _, l := range lower {
		if l == "proper" || l == "repack" || (len(l) == 7 && strings.HasPrefix(l, "repack") && l[6] >= '0' && l[6] <= '9') {
			r.Repack = true
		}
	}

	dv := has("dv", "dovi") || (has("dolby") && has("vision"))
	hdr := has("hdr", "hdr10", "hdr10+", "hdr10plus")
	switch {
	case dv && hdr:
		r.HDR = "DV.HDR"
	case hdr:
		r.HDR = "HDR"
	case dv && r.Remux:
		// A UHD remux with Dolby Vision carries an HDR10 base layer.
		r.HDR = "DV.HDR"
	case dv:
		r.HDR = "DV"
	default:
		r.HDR = "SDR"
	}

	for _, l := range lower {
		switch l {
		case "web-dl", "webdl", "web":
			r.Format = "WEB-DL"
		case "webrip":
			r.Format = "WEBRip"
		case "bluray", "blu-ray", "bdrip", "brrip":
			r.Format = "BluRay"
		case "hdtv":
			r.Format = "HDTV"
		case "dvdrip":
			r.Format = "DVDRip"
		case "hdrip":
			r.Format = "HDRip"
		}
		if r.Format != "" {
			break
		}
	}

	r.Source = findSource(toks)
	r.Surround = reSurr.MatchString(meta) || reSurr.MatchString(strings.Join(tagToks, " "))
}

func hasRes(all []string) bool {
	for _, t := range all {
		if reRes.MatchString(t) {
			return true
		}
	}
	return false
}

func normRes(t string) string {
	switch strings.ToLower(t) {
	case "2160p", "4k":
		return "2160p"
	case "1080p", "1080i":
		return "1080p"
	case "720p":
		return "720p"
	}
	return "480p" // 360p, 480p, 540p, 576p: all standard definition
}

func findSource(toks []string) string {
	for i, t := range toks {
		u := strings.ToUpper(t)
		if !knownSource[u] {
			continue
		}
		if u == "MA" && i > 0 {
			p := strings.ToLower(toks[i-1])
			if strings.HasPrefix(p, "dts") || strings.HasPrefix(p, "truehd") {
				continue // DTS-HD.MA is audio, not a service
			}
		}
		return u
	}
	for i := 1; i < len(toks); i++ {
		switch strings.ToLower(toks[i]) {
		case "web-dl", "webdl", "web", "webrip":
			p := toks[i-1]
			if reSource.MatchString(p) && !notSource[strings.ToUpper(p)] && !reRes.MatchString(p) {
				return p
			}
		}
	}
	return ""
}

// tokens splits release metadata on dots, spaces and underscores, trimming
// brackets and parentheses.
func tokens(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool {
		return r == '.' || r == '_' || unicode.IsSpace(r)
	})
	out := f[:0]
	for _, t := range f {
		t = strings.Trim(t, "()[]{},;")
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// displayTitle turns the part of a name before its marker into a title. A year
// or a country tag directly before the marker is shown in brackets.
func displayTitle(raw string, scene bool) string {
	raw = reTrimSep.ReplaceAllString(raw, "")
	if scene {
		raw = stripGroupPrefix(raw)
		raw = dotsToSpaces(raw)
	}
	raw = strings.Join(strings.Fields(raw), " ")
	raw = strings.TrimSpace(strings.TrimRight(raw, " -"))
	words := strings.Fields(raw)
	if n := len(words); n > 1 {
		last := words[n-1]
		if isYear(last) || countryTags[last] {
			words[n-1] = "(" + last + ")"
			raw = strings.Join(words, " ")
		}
	}
	return raw
}

func isYear(s string) bool {
	if len(s) != 4 {
		return false
	}
	n, err := strconv.Atoi(s)
	return err == nil && n >= 1900 && n <= 2099
}

// stripGroupPrefix drops a lowercase scene-group prefix: "teneighty-g.a.s".
func stripGroupPrefix(s string) string {
	i := strings.Index(s, "-")
	if i < 1 || i > 15 || s[0] < 'a' && s[0] > '9' || unicode.IsUpper(rune(s[0])) {
		return s
	}
	for _, c := range s[:i] {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return s
		}
	}
	return s[i+1:]
}

// dotsToSpaces replaces dots and underscores with spaces but keeps the dots of
// an acronym (two or more single letters in a row: S.W.A.T).
func dotsToSpaces(s string) string {
	parts := strings.Split(s, ".")
	var b strings.Builder
	for i := 0; i < len(parts); i++ {
		j := i
		for j < len(parts) && len([]rune(parts[j])) == 1 && unicode.IsLetter([]rune(parts[j])[0]) {
			j++
		}
		if j-i >= 2 {
			b.WriteString(strings.Join(parts[i:j], "."))
			if j < len(parts) {
				b.WriteString(". ")
			}
			i = j - 1
			continue
		}
		b.WriteString(parts[i])
		if i < len(parts)-1 {
			b.WriteByte(' ')
		}
	}
	return strings.ReplaceAll(b.String(), "_", " ")
}

// NormalizeTitle makes a title comparable: lower case, "&" as "and",
// apostrophes dropped, other punctuation as spaces, a leading article kept,
// and an acronym's separate letters joined ("S.W.A.T." and "SWAT" agree).
func NormalizeTitle(s string) string {
	s = strings.NewReplacer("&", " and ", "'", "", "’", "", "‘", "").Replace(s)
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var out []string
	for i := 0; i < len(words); i++ {
		j := i
		for j < len(words) && len([]rune(words[j])) == 1 && unicode.IsLetter([]rune(words[j])[0]) {
			j++
		}
		if j-i >= 2 {
			out = append(out, strings.Join(words[i:j], ""))
			i = j - 1
			continue
		}
		out = append(out, words[i])
	}
	return strings.Join(out, " ")
}

// bracketGroups returns the contents of each top-level [ … ] group, trimmed.
// Nested brackets stay inside their group.
func bracketGroups(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '[':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ']':
			if depth > 0 {
				depth--
				if depth == 0 {
					out = append(out, strings.TrimSpace(s[start:i]))
				}
			}
		}
	}
	return out
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
