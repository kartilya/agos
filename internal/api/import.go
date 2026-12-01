package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/feeds"
	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/release"
	"getagos.app/agos/internal/rutorrent"
)

const (
	noRutorrentFolder = "That folder has no ruTorrent RSS settings in it."
	noRutorrentAccess = "Agos isn't allowed to read that folder."
	badRutorrentFiles = "Those RSS settings couldn't be read."
	needFullPath      = "Enter the full path of the folder, starting with /."
	folderNote        = "ruTorrent saved this one to its own folder. Agos files it by label."
	importFeedEvery   = 300
)

// feedNotImportedProblem is what an imported show says when its ruTorrent
// filter was tied to a feed that was not brought over.
const feedNotImportedProblem = "Its ruTorrent feed wasn't brought over. Pick a feed to turn it on."

type importRequest struct {
	Path string `json:"path"`
	// Only, for the import itself, names the filters to bring over as shows,
	// by the names the read returned. Absent means every one Agos can follow;
	// empty means none (the feeds and the history still come over).
	Only *[]string `json:"only"`
}

type importFeedBody struct {
	Name  string `json:"name"`
	URL   string `json:"url"` // masked
	Known bool   `json:"known"`
}

type importShowBody struct {
	Name               string `json:"name"`
	Text               string `json:"text"`
	Known              bool   `json:"known"`
	EnabledInRutorrent bool   `json:"enabledInRutorrent"`
	Note               string `json:"note"`
	// WillUpdate: a paused follow of this name from an earlier import differs
	// from this filter only in its match mode, and the import will correct it.
	WillUpdate bool `json:"willUpdate"`
}

type byHandBody struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Why     string `json:"why"`
}

type plannedFeed struct {
	hash  string
	feed  db.Feed
	known bool
}

type plannedShow struct {
	name     string
	spec     follow.Show
	feedHash string
	known    bool
	enabled  bool // in ruTorrent
	note     string
	respec   *db.Respec // set when an earlier import's paused follow gets this mode
}

// importPlan is what an import would do, worked out from ruTorrent's files and
// what Agos already holds. Reading shows it; importing stores it.
type importPlan struct {
	feeds  []plannedFeed
	shows  []plannedShow
	byHand []byHandBody
	pasts  []db.Grab // not yet in the grab table
	// episodes is how many of pasts name their episode (torrents still in rtorrent).
	episodes int
	problem  string
}

// readRutorrent reads the settings folder; status is 0 when all is well.
func readRutorrent(path string) (rutorrent.RSS, int, string) {
	if strings.TrimSpace(path) == "" || !filepath.IsAbs(path) {
		return rutorrent.RSS{}, http.StatusUnprocessableEntity, needFullPath
	}
	path = filepath.Clean(path)
	st, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrPermission):
		return rutorrent.RSS{}, http.StatusUnprocessableEntity, noRutorrentAccess
	case err != nil || !st.IsDir():
		return rutorrent.RSS{}, http.StatusUnprocessableEntity, noRutorrentFolder
	}
	rss, err := rutorrent.ReadRSS(path)
	switch {
	case err == nil:
		return rss, 0, ""
	case errors.Is(err, fs.ErrPermission):
		return rutorrent.RSS{}, http.StatusUnprocessableEntity, noRutorrentAccess
	case errors.Is(err, os.ErrNotExist):
		return rutorrent.RSS{}, http.StatusUnprocessableEntity, noRutorrentFolder
	}
	return rutorrent.RSS{}, http.StatusUnprocessableEntity, badRutorrentFiles
}

func truncRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

// commonLabel is the label most of the given filters use, "" when none has a
// usable one. Ties go to the label that sorts first.
func commonLabel(filters []rutorrent.Filter, hash string) string {
	count := map[string]int{}
	for _, f := range filters {
		if f.FeedHash == hash && f.Label != "" && client.CheckLabel(f.Label) == nil {
			count[f.Label]++
		}
	}
	best, n := "", 0
	for l, c := range count {
		if c > n || c == n && l < best {
			best, n = l, c
		}
	}
	return best
}

func (s *server) planImport(rss rutorrent.RSS, only *[]string) (importPlan, error) {
	var ticked map[string]bool
	if only != nil {
		ticked = map[string]bool{}
		for _, n := range *only {
			ticked[n] = true
		}
	}
	var p importPlan
	haveFeeds, err := s.deps.DB.ListFeeds()
	if err != nil {
		return p, err
	}
	haveShows, err := s.deps.DB.ListShows()
	if err != nil {
		return p, err
	}
	urls := map[string]bool{}
	for _, f := range haveFeeds {
		urls[f.URL] = true
	}
	newFeeds := 0
	for _, f := range rss.Feeds {
		if feeds.Mask(f.URL) == "" { // not a web address Agos could poll
			continue
		}
		name := truncRunes(strings.TrimSpace(f.Name), 60)
		if name == "" {
			name = "ruTorrent feed"
		}
		known := urls[f.URL]
		if !known {
			newFeeds++
			urls[f.URL] = true
		}
		p.feeds = append(p.feeds, plannedFeed{hash: f.Hash, known: known, feed: db.Feed{
			Name: name, URL: f.URL, Label: commonLabel(rss.Filters, f.Hash), Every: importFeedEvery, Enabled: f.Enabled}})
	}

	names := map[string]bool{}
	rowOf := map[string]db.ShowRow{}
	for _, r := range haveShows {
		names[strings.ToLower(r.Name)] = true
		rowOf[strings.ToLower(r.Name)] = r
	}
	taken := map[string]bool{} // names used in this batch
	newShows := 0
	for _, f := range rss.Filters {
		if f.Label != "" && client.CheckLabel(f.Label) != nil {
			f.Label = ""
		}
		c := rutorrent.Convert(f)
		if c.Show == nil {
			p.byHand = append(p.byHand, byHandBody{Name: f.Name, Pattern: f.Pattern, Why: c.Why})
			continue
		}
		base := truncRunes(strings.TrimSpace(f.Name), 80)
		if base == "" {
			base = "ruTorrent filter"
		}
		name := base
		for n := 2; taken[strings.ToLower(name)]; n++ {
			suffix := " (" + strconv.Itoa(n) + ")"
			name = truncRunes(base, 80-len([]rune(suffix))) + suffix
		}
		taken[strings.ToLower(name)] = true
		if ticked != nil && !ticked[name] { // named as the read named it, then left out
			continue
		}
		ps := plannedShow{name: name, spec: *c.Show, feedHash: f.FeedHash, known: names[strings.ToLower(name)], enabled: f.Enabled}
		if f.Directory != "" {
			ps.note = folderNote
		}
		if row, ok := rowOf[strings.ToLower(name)]; ok && row.Source == "rutorrent" && !row.Enabled {
			if to, ok := withModeOnly(row.Spec, *c.Show); ok {
				ps.respec = &db.Respec{ID: row.ID, From: row.Spec, To: to}
			}
		}
		if !ps.known {
			newShows++
		}
		p.shows = append(p.shows, ps)
	}

	switch {
	case len(haveFeeds)+newFeeds > maxFeeds:
		p.problem = fmt.Sprintf("Agos follows up to %d feeds. It has %d and this would add %d.", maxFeeds, len(haveFeeds), newFeeds)
	case len(haveShows)+newShows > maxShows:
		p.problem = fmt.Sprintf("Agos follows up to %d shows. It has %d and this would add %d.", maxShows, len(haveShows), newShows)
	}

	// History: what Agos doesn't already hold. A past with neither link nor
	// hash can't be recognised again, so it is left out.
	var links, hashes []string
	for _, h := range rss.History {
		switch {
		case h.Link != "":
			links = append(links, h.Link)
		case h.Hash != "":
			hashes = append(hashes, h.Hash)
		}
	}
	knownLinks, err := s.deps.DB.KnownLinks(links)
	if err != nil {
		return p, err
	}
	knownHashes, err := s.deps.DB.KnownHashes(hashes)
	if err != nil {
		return p, err
	}
	seen := map[string]bool{}
	for _, h := range rss.History {
		switch {
		case h.Link != "":
			if knownLinks[h.Link] || seen["l"+h.Link] {
				continue
			}
			seen["l"+h.Link] = true
		case h.Hash != "":
			if knownHashes[h.Hash] || seen["h"+h.Hash] {
				continue
			}
			seen["h"+h.Hash] = true
		default:
			continue
		}
		g := db.Grab{Link: h.Link, Hash: h.Hash, At: h.At, State: "grabbed", Source: "rutorrent"}
		// A torrent still in rtorrent names its episode, so that episode counts
		// as had, not just this one link. One since removed stays link-only.
		if h.Hash != "" && s.deps.Store != nil {
			if t, ok := s.deps.Store.Get(strings.ToUpper(h.Hash)); ok {
				g.Episode = release.Parse(t.Name).EpisodeKey()
			}
		}
		if g.Episode != "" {
			p.episodes++
		}
		p.pasts = append(p.pasts, g)
	}
	return p, nil
}

func (s *server) readImport(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req importRequest
	if !readJSON(w, r, &req) {
		return
	}
	rss, status, msg := readRutorrent(req.Path)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	p, err := s.planImport(rss, nil)
	if err != nil {
		s.fail(w, "planning the ruTorrent import", err)
		return
	}
	out := struct {
		Feeds   []importFeedBody `json:"feeds"`
		Shows   []importShowBody `json:"shows"`
		ByHand  []byHandBody     `json:"byHand"`
		History int              `json:"history"`
		Problem string           `json:"problem"`
	}{Feeds: []importFeedBody{}, Shows: []importShowBody{}, ByHand: p.byHand, History: len(p.pasts), Problem: p.problem}
	if out.ByHand == nil {
		out.ByHand = []byHandBody{}
	}
	for _, f := range p.feeds {
		out.Feeds = append(out.Feeds, importFeedBody{Name: f.feed.Name, URL: feeds.Mask(f.feed.URL), Known: f.known})
	}
	for _, sh := range p.shows {
		out.Shows = append(out.Shows, importShowBody{Name: sh.name, Text: follow.Describe(sh.spec, sh.name),
			Known: sh.known, EnabledInRutorrent: sh.enabled, Note: sh.note, WillUpdate: sh.respec != nil})
	}
	writeJSON(w, http.StatusOK, out)
}

// withModeOnly reports whether a stored spec is an older import's "contains"
// that now converts to "starts", differing in nothing else, and returns the
// stored spec with "starts". Any other mode is the owner's choice and stays.
// The start time and feeds are the import's own and are not compared.
func withModeOnly(stored string, conv follow.Show) (string, bool) {
	var sp follow.Show
	if json.Unmarshal([]byte(stored), &sp) != nil || sp.Match.Mode != "contains" || conv.Match.Mode != "starts" {
		return "", false
	}
	a, b := tidy(sp), tidy(conv)
	a.Since, b.Since, a.Feeds, b.Feeds = 0, 0, nil, nil
	a.Match.Mode = b.Match.Mode
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	if string(ra) != string(rb) {
		return "", false
	}
	sp.Match.Mode = conv.Match.Mode
	out, err := json.Marshal(tidy(sp))
	return string(out), err == nil
}

// countWords says "58 shows", "1 feed", "2,890 past grabs".
func countWords(n int, one, many string) string {
	digits := strconv.Itoa(n)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	if n == 1 {
		return digits + " " + one
	}
	return digits + " " + many
}

func (s *server) runImport(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req importRequest
	if !readJSON(w, r, &req) {
		return
	}
	rss, status, msg := readRutorrent(req.Path)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	p, err := s.planImport(rss, req.Only)
	if err != nil {
		s.fail(w, "planning the ruTorrent import", err)
		return
	}
	if p.problem != "" {
		writeError(w, http.StatusUnprocessableEntity, p.problem)
		return
	}
	now := s.deps.Clock().Unix()
	imp := db.Import{Grabs: p.pasts}
	for _, sh := range p.shows {
		if sh.respec != nil {
			imp.Respecs = append(imp.Respecs, *sh.respec)
		}
	}
	hashIndex := map[string]int{}
	for i, f := range p.feeds {
		f.feed.Created = now
		imp.Feeds = append(imp.Feeds, f.feed)
		hashIndex[f.hash] = i
	}
	var buildErr error
	imp.Shows = func(ids []int64) []db.ShowRow {
		rows := []db.ShowRow{}
		for _, sh := range p.shows {
			sp := sh.spec
			sp.Since = now
			sp.Feeds = []int64{}
			problem := ""
			if i, ok := hashIndex[sh.feedHash]; ok && sh.feedHash != "" {
				sp.Feeds = []int64{ids[i]}
			} else if sh.feedHash != "" {
				// Tied to a feed that did not come over: an empty list would
				// follow every feed, so it waits for the owner to pick one.
				problem = feedNotImportedProblem
			}
			raw, err := json.Marshal(tidy(sp))
			if err != nil {
				buildErr = err
				continue
			}
			rows = append(rows, db.ShowRow{Name: sh.name, Spec: string(raw), Enabled: false, Created: now, Source: "rutorrent", Problem: problem})
		}
		return rows
	}
	imp.Activity = func(nf, ns, ng int) db.Activity {
		return db.Activity{At: now, Kind: "imported", Name: "ruTorrent",
			Detail: strings.Join([]string{countWords(ns, "show", "shows"), countWords(nf, "feed", "feeds"), countWords(ng, "past grab", "past grabs")}, ", ")}
	}
	nf, ns, ng, nu, err := s.deps.DB.ImportFollow(imp)
	if err == nil {
		err = buildErr
	}
	if err != nil {
		s.fail(w, "importing from ruTorrent", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"feeds": nf, "shows": ns, "updated": nu, "history": ng, "historyEpisodes": p.episodes, "byHand": len(p.byHand)})
}
