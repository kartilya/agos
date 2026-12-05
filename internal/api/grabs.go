package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/follow"
)

// deleteGrab dismisses a failed grab. The row is kept as "dismissed", so the
// engine never tries that copy again and is free to take another copy of the
// episode. (Deleting the row made the engine try the same link afresh, and a
// link that is gone for good brought the card straight back.)
func (s *server) deleteGrab(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "That grab no longer exists.")
		return
	}
	g, found, err := s.deps.DB.GetGrab(id)
	if err != nil {
		s.log().Error("reading a grab", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	switch {
	case !found:
		writeError(w, http.StatusNotFound, "That grab no longer exists.")
		return
	case g.State != "failed":
		writeError(w, http.StatusConflict, "Only a failed grab can be dismissed.")
		return
	}
	if err := s.deps.DB.DismissGrab(id); err != nil {
		s.log().Error("dismissing a grab", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// grabsPerPage is how many of a show's grabs one page lists.
const grabsPerPage = 10

// grabRow is one torrent a followed show took, as its page lists it. It never
// carries the grab's link: a feed's links hold the tracker's passkey.
type grabRow struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`   // "Severance S03E06"
	Title  string `json:"title"`  // the release name; empty when only ruTorrent's history knows it
	At     int64  `json:"at"`     // unix seconds
	State  string `json:"state"`  // grabbed, retry, failed or dismissed
	Reason string `json:"reason"` // why a failed, dismissed or retried grab didn't go through
	Source string `json:"source"` // agos, or rutorrent for imported history
	Hash   string `json:"hash"`   // set only while the torrent is still in rtorrent
}

// showGrabs lists what one followed show took, newest first, a page at a time:
// its own grabs in any state, and ruTorrent's imported history where the
// engine counts it as this show's (the same test BuildInputs applies).
func (s *server) showGrabs(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchShow)
		return
	}
	row, found, err := s.deps.DB.GetShow(id)
	if err != nil {
		s.fail(w, "reading a show", err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, noSuchShow)
		return
	}
	var sp follow.Show
	if err := json.Unmarshal([]byte(row.Spec), &sp); err != nil {
		s.fail(w, "reading a show's settings", err)
		return
	}
	wd, err := s.loadWorld()
	if err != nil {
		s.fail(w, "reading grabs", err)
		return
	}
	stored, _, err := wd.itemsFor(sp)
	if err != nil {
		s.fail(w, "reading feed items", err)
		return
	}
	type hadKey struct {
		link, hash string
		at         int64
	}
	had := map[hadKey]bool{}
	for _, h := range follow.BuildInputs(sp, id, stored, wd.grabs, wd.now).Had {
		had[hadKey{h.Link, h.Hash, h.At}] = true
	}
	titleOf := map[string]string{}
	for _, fi := range stored {
		if fi.Link != "" {
			titleOf[fi.Link] = fi.Title
		}
	}
	rows := []grabRow{}
	for _, g := range wd.grabs {
		mine := g.ShowID == id
		if !mine && !(g.Outside() && g.State == "grabbed" && had[hadKey{g.Link, g.Hash, g.At}]) {
			continue
		}
		gr := grabRow{ID: g.ID, Title: g.Title, At: g.At, State: g.State, Reason: g.Reason, Source: g.Source}
		if g.Hash != "" && s.deps.Store != nil {
			if t, ok := s.deps.Store.Get(strings.ToUpper(g.Hash)); ok {
				gr.Hash = t.Hash
				if gr.Title == "" {
					gr.Title = t.Name
				}
			}
		}
		if gr.Title == "" {
			gr.Title = titleOf[g.Link]
		}
		if gr.Name = grabName(gr.Title); gr.Name == "" {
			gr.Name = row.Name // history whose torrent and feed listing are both gone
		}
		rows = append(rows, gr)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].At != rows[j].At {
			return rows[i].At > rows[j].At
		}
		return rows[i].ID > rows[j].ID
	})
	pages := max(1, (len(rows)+grabsPerPage-1)/grabsPerPage)
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = min(max(page, 1), pages)
	from := (page - 1) * grabsPerPage
	writeJSON(w, http.StatusOK, map[string]any{
		"total": len(rows), "page": page, "pages": pages, "per": grabsPerPage,
		"grabs": rows[from:min(from+grabsPerPage, len(rows))],
	})
}
