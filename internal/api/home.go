package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
	"getagos.app/agos/internal/rules"
	"getagos.app/agos/internal/state"
	"getagos.app/agos/internal/unstick"
)

const (
	keyExcludeLabel   = "attention.excludeLabel"
	keyMinFreePercent = "disk.minFreePercent"
	defaultMinFree    = 10.0
	weekDays          = 7

	defaultActivityLimit = 50
	maxActivityLimit     = 200
)

// excludeLabel is the label whose torrents never appear in "Waiting for you".
func (s *server) excludeLabel() string { return s.deps.DB.GetDefault(keyExcludeLabel, "") }

// minFreePercent is the free-space limit under which a disk is reported low.
func (s *server) minFreePercent() float64 {
	v, err := strconv.ParseFloat(s.deps.DB.GetDefault(keyMinFreePercent, ""), 64)
	if err != nil || v < 0 || v > 50 {
		return defaultMinFree
	}
	return v
}

func (s *server) diskReadings() []attention.Disk {
	if s.deps.Disks == nil || !s.deps.Client.Capabilities().Disks {
		return nil
	}
	return s.deps.Disks.Disks()
}

// attentionNow works out what needs the person from what is in memory and in
// the database; it never asks rtorrent.
func (s *server) attentionNow() []attention.Item {
	items, _ := s.attentionAndDisks(s.deps.Store.Snapshot())
	return items
}

func (s *server) attentionAndDisks(snap state.Snapshot) ([]attention.Item, []attention.DiskView) {
	now := s.deps.Clock().Unix()
	problems, err := s.deps.DB.OpenProblems()
	if err != nil {
		s.log().Error("reading problems", "err", err)
	}
	set := attention.Settings{
		ExcludeLabel:   s.excludeLabel(),
		MinFreePercent: s.minFreePercent(),
		StartedAt:      s.started,
		ClientName:     s.clientName(),
		Packs:          s.deps.Packs,
	}
	if s.deps.Mover != nil {
		set.MoverEnabled, set.DownloadDir = s.deps.Mover.Settings().Enabled, s.deps.Mover.DownloadDir()
	}
	disks := s.diskReadings()
	views := make([]attention.DiskView, 0, len(disks))
	for _, d := range disks {
		views = append(views, attention.View(d, set.MinFreePercent, now))
	}
	return attention.Items(snap, problems, disks, set, append(append(s.ruleItems(snap, disks, now), s.grabItems()...), s.stuckItems(snap, set.ExcludeLabel)...), now), views
}

// stuckItems are the hash checks rtorrent queued and never ran, after Agos
// has restarted each as often as it will.
func (s *server) stuckItems(snap state.Snapshot, exclude string) []attention.Item {
	if s.deps.Stuck == nil || !s.deps.Client.Capabilities().Unstick {
		return nil
	}
	stuck := s.deps.Stuck.GivenUp()
	if len(stuck) == 0 {
		return nil
	}
	byHash := make(map[string]client.Torrent, len(snap.Torrents))
	for _, t := range snap.Torrents {
		byHash[t.Hash] = t
	}
	var items []attention.Item
	for _, c := range stuck {
		t, ok := byHash[c.Hash]
		if !ok || (exclude != "" && t.Label == exclude) {
			continue
		}
		items = append(items, attention.Item{
			Kind: attention.KindStuck, Hash: t.Hash, Name: t.Name,
			Reason:  fmt.Sprintf("rtorrent queued its check and never ran it. Agos restarted the check %d times.", unstick.MaxTries),
			Since:   c.Since,
			Actions: []string{"recheck", "remove"},
		})
	}
	return items
}

// ruleItems are the rule cards: one per rule that is switched on, has an
// action, matches something not already in the queue, and whose card is not
// the one the owner said "Not now" to.
func (s *server) ruleItems(snap state.Snapshot, disks []attention.Disk, now int64) []attention.Item {
	rows, err := s.deps.DB.ListSaved()
	if err != nil {
		s.log().Error("listing saved filters", "err", err)
		return nil
	}
	var items []attention.Item
	for _, row := range rows {
		if !row.Enabled || row.Action == rules.ActionNone {
			continue
		}
		var sen rules.Sentence
		if err := json.Unmarshal([]byte(row.Sentence), &sen); err != nil {
			s.log().Error("reading a saved filter", "id", row.ID, "err", err)
			continue
		}
		info, _, _ := s.ruleCard(row, sen, snap, disks, now)
		if info == nil || info.Fingerprint == row.Snoozed {
			continue
		}
		items = append(items, attention.Item{
			Kind: attention.KindRule, Name: row.Name,
			Reason:  ruleReason(info.Count, rules.Describe(sen), sen.Label),
			Since:   row.Created,
			Actions: []string{"runRule"},
			Rule:    info,
		})
	}
	return items
}

// ruleCard is what a rule's card says now (attention.Item.Rule), nil when the
// rule offers nothing. Home's card and the 409 a stale run or snooze gets both
// come from here, so the two can't drift. It also returns the set itself and
// how many torrents ruleSet left out.
func (s *server) ruleCard(row db.Saved, sen rules.Sentence, snap state.Snapshot, disks []attention.Disk, now int64) (*attention.RuleInfo, rules.Result, int) {
	res, fp, excluded := s.ruleSet(sen, row.Action, snap, now)
	if res.Count == 0 {
		return nil, res, excluded
	}
	info := &attention.RuleInfo{ID: row.ID, Action: row.Action, Count: res.Count, Size: res.Size, Fingerprint: fp}
	if row.Action == rules.ActionRemoveData {
		if d, ok := s.downloadDisk(disks); ok {
			info.DiskFrom, info.DiskTo, _ = d.UsedAfter(res.Size, now)
		}
	}
	return info, res, excluded
}

// grabItems are the followed-show grabs that gave up, one card each, until the
// row is dismissed.
func (s *server) grabItems() []attention.Item {
	grabs, err := s.deps.DB.FailedGrabs() // not the thousands of imported ones
	if err != nil {
		s.log().Error("reading grabs", "err", err)
		return nil
	}
	var items []attention.Item
	var names map[int64]string
	for _, g := range grabs {
		if g.State != "failed" {
			continue
		}
		if names == nil {
			names = map[int64]string{}
			if rows, err := s.deps.DB.ListShows(); err == nil {
				for _, r := range rows {
					names[r.ID] = r.Name
				}
			}
		}
		items = append(items, attention.Item{
			Kind: attention.KindGrab, Name: grabName(g.Title), Reason: g.Reason, Since: g.At,
			Actions: []string{"dismissGrab"},
			Grab:    &attention.GrabInfo{ID: g.ID, ShowID: g.ShowID, Show: names[g.ShowID]},
		})
	}
	return items
}

// grabName is a release name as a person reads it: "Severance S03E06".
func grabName(title string) string {
	r := release.Parse(title)
	if r.Title == "" {
		return title
	}
	switch {
	case r.Pack && r.Season >= 0:
		return fmt.Sprintf("%s S%02d", r.Title, r.Season)
	case r.Season >= 0 && r.Episode >= 0:
		return fmt.Sprintf("%s S%02dE%02d", r.Title, r.Season, r.Episode)
	case r.AirDate != "":
		return r.Title + " " + r.AirDate
	}
	return r.Title
}

// downloadDisk is the disk that holds rtorrent's download folder. Until that
// folder is known it is the first disk, which is where the checker lists it.
func (s *server) downloadDisk(disks []attention.Disk) (attention.Disk, bool) {
	dir := ""
	if s.deps.Mover != nil {
		dir = s.deps.Mover.DownloadDir()
	}
	for _, d := range disks {
		if dir == "" {
			return d, true
		}
		for _, p := range append([]string{d.Path}, d.Paths...) {
			if path.Clean(p) == dir {
				return d, true
			}
		}
	}
	return attention.Disk{}, false
}

// ruleReason puts a count in front of a rule's description: "2 TV torrents
// that finished more than 3 weeks ago", "1 torrent that has finished". A
// description that starts with a label keeps the label as typed.
func ruleReason(n int, text string, label *string) string {
	lead := "Torrents"
	if label != nil && *label != "" {
		lead = *label + " torrents"
	}
	rest, ok := strings.CutPrefix(text, lead)
	if !ok {
		return fmt.Sprintf("%d %s", n, text)
	}
	noun := "torrents"
	if n == 1 {
		noun = "torrent"
		for _, v := range [][2]string{{" that are ", " that is "}, {" that have ", " that has "}} {
			if after, ok := strings.CutPrefix(rest, v[0]); ok {
				rest = v[1] + after
				break
			}
		}
	}
	if label != nil && *label != "" {
		noun = *label + " " + noun
	}
	return fmt.Sprintf("%d %s%s", n, noun, rest)
}

type weekDay struct {
	Day      string `json:"day"`
	Finished int    `json:"finished"`
	Bytes    int64  `json:"bytes"`
}

type homeBody struct {
	Attention []attention.Item     `json:"attention"`
	Disks     []attention.DiskView `json:"disks"`
	Today     struct {
		Added    int `json:"added"`
		Finished int `json:"finished"`
	} `json:"today"`
	Week     []weekDay `json:"week"`
	Arriving []string  `json:"arriving"`
}

// home answers with everything the home screen shows. It reads memory and the
// database only.
func (s *server) home(w http.ResponseWriter, r *http.Request, _ auth.User) {
	snap := s.deps.Store.Snapshot()
	var h homeBody
	h.Attention, h.Disks = s.attentionAndDisks(snap)
	h.Arriving = []string{}
	for _, t := range snap.Torrents {
		if t.Status == client.StatusDownloading {
			h.Arriving = append(h.Arriving, t.Hash)
		}
	}

	// Days begin where the person is: ?tz=<IANA name> is the browser's time
	// zone. Without it, or with a name Go doesn't know, they are the server's
	// local days. The last seven, today included.
	loc := s.deps.Location
	if v := r.URL.Query().Get("tz"); v != "" && v != "Local" {
		if l, err := time.LoadLocation(v); err == nil {
			loc = l
		}
	}
	now := s.deps.Clock().In(loc)
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, loc)
	first := today.AddDate(0, 0, -(weekDays - 1))
	h.Week = make([]weekDay, weekDays)
	index := map[string]int{}
	for i := range h.Week {
		day := first.AddDate(0, 0, i).Format("2006-01-02")
		h.Week[i].Day = day
		index[day] = i
	}
	rows, err := s.deps.DB.ActivitySince(first.Unix(), []string{"added", "finished"})
	if err != nil {
		s.log().Error("reading activity", "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	for _, a := range rows {
		at := time.Unix(a.At, 0).In(loc)
		if at.After(now) {
			continue
		}
		i, ok := index[at.Format("2006-01-02")]
		if !ok {
			continue
		}
		switch a.Kind {
		case "added":
			if i == weekDays-1 {
				h.Today.Added++
			}
		case "finished":
			h.Week[i].Finished++
			if n, err := strconv.ParseInt(a.Detail, 10, 64); err == nil && n > 0 {
				h.Week[i].Bytes += n
			}
			if i == weekDays-1 {
				h.Today.Finished++
			}
		}
	}
	// With ?since=<unix seconds> (the client's own local midnight) today's two
	// counts are exact, counted by the database from that instant. A missing or
	// malformed value leaves the server-local-day counts above.
	if v := r.URL.Query().Get("since"); v != "" {
		if from, err := strconv.ParseInt(v, 10, 64); err == nil && from > 0 {
			counts, err := s.deps.DB.CountActivity(from, now.Unix(), []string{"added", "finished"})
			if err != nil {
				s.log().Error("counting activity", "err", err)
				writeError(w, http.StatusInternalServerError, "Something went wrong.")
				return
			}
			h.Today.Added, h.Today.Finished = counts["added"], counts["finished"]
		}
	}
	writeJSON(w, http.StatusOK, h)
}

// activity lists the log, newest first, a page at a time.
func (s *server) activity(w http.ResponseWriter, r *http.Request, _ auth.User) {
	q := r.URL.Query()
	limit := defaultActivityLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "limit must be a whole number from 1 up.")
			return
		}
		limit = min(n, maxActivityLimit)
	}
	var before int64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "before must be an activity ID.")
			return
		}
		before = n
	}
	var kinds []string
	for _, k := range strings.Split(q.Get("kinds"), ",") {
		if k = strings.TrimSpace(k); k != "" {
			kinds = append(kinds, k)
		}
	}
	// A hash that is not a torrent's (wrong length or characters) matches no
	// row, so it gets an empty list rather than an error.
	hash := strings.TrimSpace(q.Get("hash"))
	if hash != "" && !validHash(hash) {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "next": 0})
		return
	}
	items, err := s.deps.DB.ListActivityFor(hash, before, limit, kinds)
	if err != nil {
		s.log().Error("reading activity", "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	// next is the ID to pass as before for the following page; 0 when this
	// page was the last.
	var next int64
	if len(items) == limit {
		next = items[len(items)-1].ID
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
}

// validHash is true for a 40-character hex string, the form rtorrent uses.
func validHash(h string) bool {
	if len(h) != 40 {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}
