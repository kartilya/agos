package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/release"
)

const (
	maxShows       = 500
	previewRows    = 200
	titlesLimit    = 20
	noSuchShow     = "That show no longer exists."
	feedsMissing   = "That feed no longer exists."
	showNameLength = "A show's name can be 1 to 80 characters."
)

type lastGrab struct {
	Title string `json:"title"`
	At    int64  `json:"at"`
}

// showBody is a followed show as the interface sees it.
type showBody struct {
	ID      int64       `json:"id"`
	Name    string      `json:"name"`
	Spec    follow.Show `json:"spec"`
	Enabled bool        `json:"enabled"`
	Source  string      `json:"source"`
	Text    string      `json:"text"`
	Usual   string      `json:"usual"`
	Last    *lastGrab   `json:"last"`
	Waiting int         `json:"waiting"`
	Grabs   int         `json:"grabs"`
	Problem string      `json:"problem"`
	Titles  int         `json:"titles"`
}

// world is everything the shows' bodies and the preview read, loaded once per
// request: the distinct series keys, not the items. A show's own items are
// loaded when it is looked at, and only those of the series it matches.
type world struct {
	db       *db.DB
	now      int64
	series   *follow.Series
	grabs    []db.Grab
	bestRaw  map[string]db.SeriesBest
	best     map[string]follow.Best
	bestKeys []string
}

func (s *server) loadWorld() (*world, error) {
	now := s.deps.Clock().Unix()
	w := &world{db: s.deps.DB, now: now}
	var err error
	if w.series, err = follow.LoadSeries(s.deps.DB); err != nil {
		return nil, err
	}
	if w.grabs, err = s.deps.DB.AllGrabs(); err != nil {
		return nil, err
	}
	if w.bestRaw, err = s.deps.DB.SeriesBest(now - follow.BestWindow); err != nil {
		return nil, err
	}
	w.best = follow.BestMap(w.bestRaw)
	for k := range w.best {
		w.bestKeys = append(w.bestKeys, k)
	}
	sort.Strings(w.bestKeys)
	return w, nil
}

// itemsFor returns the stored items of the series sp follows on its feeds,
// oldest first, and how many distinct series that is.
func (w *world) itemsFor(sp follow.Show) ([]db.FeedItem, int, error) {
	return w.series.Items(w.db, sp, 0)
}

func tidy(sp follow.Show) follow.Show {
	sp.Kind = sp.Takes()
	if sp.Feeds == nil {
		sp.Feeds = []int64{}
	}
	if sp.Quality == nil {
		sp.Quality = []string{}
	}
	if sp.Match.Words == nil {
		sp.Match.Words = []string{}
	}
	return sp
}

func (w *world) body(row db.ShowRow) (showBody, error) {
	var sp follow.Show
	if err := json.Unmarshal([]byte(row.Spec), &sp); err != nil {
		return showBody{}, err
	}
	b := showBody{ID: row.ID, Name: row.Name, Spec: tidy(sp), Enabled: row.Enabled, Source: row.Source, Text: follow.Describe(sp, row.Name)}
	stored, titles, err := w.itemsFor(sp)
	if err != nil {
		return showBody{}, err
	}
	b.Titles = titles
	// The usual form is what Decide would aim for with each series' newest
	// episode: learned from the series' other episodes only.
	newest := map[string]string{} // series key -> its newest episode (stored is oldest first)
	for _, fi := range stored {
		if release.IsEpisodeUnit(fi.Episode) {
			newest[fi.Key] = fi.Episode
		}
	}
	var top follow.Best
	for _, k := range w.bestKeys {
		if !sp.Matches(k) {
			continue
		}
		if u := follow.UsualFor(sp, w.best[k], newest[k]); u.Resolution != "" && (top.Resolution == "" || u.Higher(top)) {
			top = u
		}
	}
	b.Usual = top.Words()
	var failedAt int64
	for _, g := range w.grabs {
		if g.ShowID != row.ID {
			continue
		}
		switch {
		case g.State == "grabbed" && g.Source == "agos":
			b.Grabs++
			if b.Last == nil || g.At >= b.Last.At {
				b.Last = &lastGrab{Title: g.Title, At: g.At}
			}
		case g.State == "failed":
			if g.At >= failedAt {
				failedAt, b.Problem = g.At, g.Reason
			}
		}
	}
	if row.Problem != "" {
		b.Problem = row.Problem
	}
	if row.Enabled && len(stored) > 0 {
		in := follow.BuildInputs(sp, row.ID, stored, w.grabs, w.now)
		for _, d := range follow.Decide(sp, in.Items, in.Had, w.best, w.now) {
			if d.Do == "wait" {
				b.Waiting++
			}
		}
	}
	return b, nil
}

func (s *server) listShows(w http.ResponseWriter, _ *http.Request, _ auth.User) {
	rows, err := s.deps.DB.ListShows()
	if err != nil {
		s.fail(w, "listing shows", err)
		return
	}
	wd, err := s.loadWorld()
	if err != nil {
		s.fail(w, "reading feed items", err)
		return
	}
	out := make([]showBody, 0, len(rows))
	for _, row := range rows {
		b, err := wd.body(row)
		if err != nil {
			s.log().Error("reading a show", "id", row.ID, "err", err)
			continue
		}
		out = append(out, b)
	}
	writeJSON(w, http.StatusOK, map[string]any{"shows": out})
}

type showRequest struct {
	Name    string      `json:"name"`
	Spec    follow.Show `json:"spec"`
	Enabled *bool       `json:"enabled"`
}

// prepare checks a request and returns the name and spec to store; status is
// 0 when all is well. except is the show being updated (0 for a new one).
func (s *server) prepare(req showRequest, except int64) (string, follow.Show, int, string) {
	name := strings.TrimSpace(req.Name)
	if n := len([]rune(name)); n < 1 || n > 80 {
		return "", req.Spec, http.StatusBadRequest, showNameLength
	}
	sp := tidy(req.Spec)
	if err := s.validateShow(sp); err != nil {
		return "", sp, http.StatusBadRequest, err.Error()
	}
	if len(sp.Feeds) > 0 {
		feeds, err := s.deps.DB.ListFeeds()
		if err != nil {
			return "", sp, http.StatusInternalServerError, wrong
		}
		have := map[int64]bool{}
		for _, f := range feeds {
			have[f.ID] = true
		}
		for _, id := range sp.Feeds {
			if !have[id] {
				return "", sp, http.StatusUnprocessableEntity, feedsMissing
			}
		}
	}
	rows, err := s.deps.DB.ListShows()
	if err != nil {
		return "", sp, http.StatusInternalServerError, wrong
	}
	if except == 0 && len(rows) >= maxShows {
		return "", sp, http.StatusBadRequest, "Agos follows up to 500 shows."
	}
	for _, r := range rows {
		if r.ID != except && strings.EqualFold(r.Name, name) {
			return "", sp, http.StatusConflict, `There is already a show called "` + name + `".`
		}
	}
	return name, sp, 0, ""
}

func fromOf(sp follow.Show) string {
	if sp.From == "" {
		return "next"
	}
	return sp.From
}

// startsAgain reports whether turning a show from off to on starts it afresh:
// a show that takes the next new episode starts from that moment, so a pause
// (or an import, which arrives paused) never brings a backlog. "This season"
// and "Everything" mean the same whenever they are turned on.
func startsAgain(wasOn, on bool, sp follow.Show) bool {
	return !wasOn && on && fromOf(sp) == "next"
}

func (s *server) writeShow(w http.ResponseWriter, status int, row db.ShowRow) {
	wd, err := s.loadWorld()
	if err != nil {
		s.fail(w, "reading feed items", err)
		return
	}
	b, err := wd.body(row)
	if err != nil {
		s.fail(w, "reading a show", err)
		return
	}
	writeJSON(w, status, b)
}

func (s *server) createShow(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req showRequest
	if !readJSON(w, r, &req) {
		return
	}
	name, sp, status, msg := s.prepare(req, 0)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	now := s.deps.Clock().Unix()
	sp.Since = now
	raw, _ := json.Marshal(sp)
	row := db.ShowRow{Name: name, Spec: string(raw), Enabled: req.Enabled == nil || *req.Enabled, Created: now}
	id, err := s.deps.DB.CreateShow(row)
	if err != nil {
		s.fail(w, "saving a show", err)
		return
	}
	row.ID = id
	s.deps.Kick()
	s.writeShow(w, http.StatusCreated, row)
}

func (s *server) updateShow(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchShow)
		return
	}
	var req showRequest
	if !readJSON(w, r, &req) {
		return
	}
	cur, found, err := s.deps.DB.GetShow(id)
	if err != nil {
		s.fail(w, "reading a show", err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, noSuchShow)
		return
	}
	name, sp, status, msg := s.prepare(req, id)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	var old follow.Show
	wasOn := cur.Enabled
	if req.Enabled != nil {
		cur.Enabled = *req.Enabled
	}
	sp.Since = s.deps.Clock().Unix()
	if json.Unmarshal([]byte(cur.Spec), &old) == nil && fromOf(old) == fromOf(sp) && !startsAgain(wasOn, cur.Enabled, sp) {
		sp.Since = old.Since
	}
	raw, _ := json.Marshal(sp)
	cur.Name, cur.Spec = name, string(raw)
	cur.Problem = "" // an edit is the owner's choice of feeds
	if _, err := s.deps.DB.UpdateShow(cur); err != nil {
		s.fail(w, "saving a show", err)
		return
	}
	s.deps.Kick()
	s.writeShow(w, http.StatusOK, cur)
}

func (s *server) deleteShow(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchShow)
		return
	}
	_, found, err := s.deps.DB.GetShow(id)
	if err != nil {
		s.fail(w, "reading a show", err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, noSuchShow)
		return
	}
	if err := s.deps.DB.DeleteShow(id); err != nil {
		s.fail(w, "deleting a show", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) setShowsEnabled(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req struct {
		IDs     []int64 `json:"ids"`
		Enabled bool    `json:"enabled"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.IDs) > maxShows {
		writeError(w, http.StatusBadRequest, "That is more shows than Agos follows.")
		return
	}
	now := s.deps.Clock().Unix()
	for _, id := range req.IDs {
		if err := s.deps.DB.TurnShow(id, req.Enabled, func(spec string, wasOn bool) string {
			var sp follow.Show
			if json.Unmarshal([]byte(spec), &sp) != nil || !startsAgain(wasOn, req.Enabled, sp) {
				return spec
			}
			sp.Since = now
			raw, _ := json.Marshal(sp)
			return string(raw)
		}); err != nil {
			s.fail(w, "turning a show on or off", err)
			return
		}
	}
	if req.Enabled {
		s.deps.Kick()
	}
	w.WriteHeader(http.StatusNoContent)
}

type previewRow struct {
	Title   string `json:"title"`
	Do      string `json:"do"`
	Reason  string `json:"reason"`
	At      int64  `json:"at"`
	Episode string `json:"episode"`
	Quality string `json:"quality"`
}

// episodeWords labels the unit an item is a copy of: "S02E08", "2026-11-25",
// "Season 2" for an episode, the year for a film, the version for anything
// else ("" when there is none).
func episodeWords(r release.Release) string {
	switch r.Kind() {
	case "film":
		return r.Year
	case "other":
		return r.Version()
	}
	switch {
	case r.AirDate != "":
		return r.AirDate
	case r.Pack:
		return "Season " + numStr(r.Season)
	case r.Season >= 0 && r.Episode >= 0:
		out := "S" + pad2(r.Season) + "E" + pad2(r.Episode)
		if r.EpisodeEnd > r.Episode {
			out += "-E" + pad2(r.EpisodeEnd)
		}
		return out
	case r.Episode >= 0:
		return "E" + pad2(r.Episode)
	}
	return ""
}

func numStr(n int) string { return strconv.Itoa(n) }

func pad2(n int) string {
	if n < 10 {
		return "0" + numStr(n)
	}
	return numStr(n)
}

func qualityWords(r release.Release) string {
	return follow.Best{Resolution: r.Resolution, HDR: r.HDR}.Words()
}

// previewDays is the span the preview covered: whole days from the oldest item
// it looked at to now, at least 1 when there was any item, 0 when none.
func previewDays(items []follow.Item, now int64) int {
	if len(items) == 0 {
		return 0
	}
	oldest := now
	for _, it := range items {
		oldest = min(oldest, it.Seen)
	}
	return max(1, int((now-oldest)/86400))
}

func (s *server) previewShow(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req struct {
		ID   int64       `json:"id"` // optional: the show being edited, so its own grabs count
		Name string      `json:"name"`
		Spec follow.Show `json:"spec"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	sp := tidy(req.Spec)
	if err := s.validateShow(sp); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.Join(sp.Match.Words, " ")
	}
	wd, err := s.loadWorld()
	if err != nil {
		s.fail(w, "reading feed items", err)
		return
	}
	// The preview pretends the show was followed at the oldest stored item, so
	// a show that starts at the next episode still shows what it would have done.
	sp.Since = 0 // every stored item counts, whatever date its feed gave it
	stored, _, err := wd.itemsFor(sp)
	if err != nil {
		s.fail(w, "reading feed items", err)
		return
	}
	in := follow.BuildInputs(sp, req.ID, stored, wd.grabs, wd.now)
	byID := map[int64]follow.Item{}
	for _, it := range in.Items {
		byID[it.ID] = it
	}
	decisions := follow.Decide(sp, in.Items, in.Had, wd.best, wd.now)
	out := map[string]any{}
	grabbed, skipped := 0, 0
	rows := []previewRow{}
	for i := len(decisions) - 1; i >= 0; i-- {
		d := decisions[i]
		switch d.Do {
		case "grab":
			grabbed++
		case "skip":
			skipped++
		}
		if len(rows) < previewRows {
			it := byID[d.ItemID]
			rows = append(rows, previewRow{Title: it.Title, Do: d.Do, Reason: d.Reason, At: it.Seen,
				Episode: episodeWords(it.R), Quality: qualityWords(it.R)})
		}
	}
	out["text"] = follow.Describe(sp, name)
	out["days"] = previewDays(in.Items, wd.now)
	out["grabbed"] = grabbed
	out["skipped"] = skipped
	out["rows"] = rows
	writeJSON(w, http.StatusOK, out)
}

func (s *server) showTitles(w http.ResponseWriter, r *http.Request, _ auth.User) {
	want := strings.Fields(release.NormalizeTitle(r.URL.Query().Get("q")))
	all, err := s.deps.DB.FeedTitles(nil)
	if err != nil {
		s.fail(w, "listing titles", err)
		return
	}
	best, err := s.deps.DB.SeriesBest(s.deps.Clock().Unix() - follow.BestWindow)
	if err != nil {
		s.fail(w, "reading the usual best copies", err)
		return
	}
	type titleBody struct {
		Title string `json:"title"`
		Key   string `json:"key"`
		Count int    `json:"count"`
		Usual string `json:"usual"`
	}
	out := []titleBody{}
	for _, t := range all {
		match := true
		for _, word := range want {
			if !strings.Contains(t.Key, word) {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		u := follow.UsualFor(follow.Show{}, follow.BestMap(map[string]db.SeriesBest{t.Key: best[t.Key]})[t.Key], t.Episode)
		out = append(out, titleBody{Title: t.Title, Key: t.Key, Count: t.Count, Usual: u.Words()})
		if len(out) == titlesLimit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"titles": out})
}
