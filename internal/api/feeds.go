package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/feeds"
	"getagos.app/agos/internal/follow"
)

const (
	maxFeeds   = 20
	noSuchFeed = "That feed no longer exists."
	notAnAddr  = "That isn't a web address."
	wrong      = "Something went wrong."
)

// feedBody is a feed as the interface sees it. The address is masked: it
// carries a passkey and never leaves the server.
type feedBody struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Label   string `json:"label"`
	Every   int    `json:"every"`
	Enabled bool   `json:"enabled"`
	Checked int64  `json:"checked"`
	OK      int64  `json:"ok"`
	Error   string `json:"error"`
	Items   int    `json:"items"`
}

func newFeedBody(f db.Feed, items int) feedBody {
	return feedBody{ID: f.ID, Name: f.Name, URL: feeds.Mask(f.URL), Label: f.Label, Every: f.Every,
		Enabled: f.Enabled, Checked: f.Checked, OK: f.OK, Error: f.Error, Items: items}
}

type feedRequest struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Label   string `json:"label"`
	Every   int    `json:"every"`
	Enabled *bool  `json:"enabled"`
}

func (s *server) fail(w http.ResponseWriter, what string, err error) {
	s.log().Error(what, "err", err)
	writeError(w, http.StatusInternalServerError, wrong)
}

func (s *server) feedWithItems(f db.Feed) feedBody {
	counts, err := s.deps.DB.FeedItemCounts()
	if err != nil {
		s.log().Error("counting feed items", "err", err)
	}
	return newFeedBody(f, counts[f.ID])
}

func (s *server) listFeeds(w http.ResponseWriter, _ *http.Request, _ auth.User) {
	list, err := s.deps.DB.ListFeeds()
	if err != nil {
		s.fail(w, "listing feeds", err)
		return
	}
	counts, err := s.deps.DB.FeedItemCounts()
	if err != nil {
		s.fail(w, "counting feed items", err)
		return
	}
	out := make([]feedBody, 0, len(list))
	for _, f := range list {
		out = append(out, newFeedBody(f, counts[f.ID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"feeds": out})
}

// cleanURL returns the address trimmed, and whether it is an http or https
// address with a host.
func cleanURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	return raw, true
}

// checkFields validates the name, label and interval; "" means fine.
func checkFeedFields(req *feedRequest) string {
	req.Name = strings.TrimSpace(req.Name)
	if n := len([]rune(req.Name)); n < 1 || n > 60 {
		return "A feed's name can be 1 to 60 characters."
	}
	if req.Every == 0 {
		req.Every = 300
	}
	if req.Every < 60 || req.Every > 86400 {
		return "Check a feed every 1 minute to 24 hours."
	}
	if client.CheckLabel(req.Label) != nil {
		return "A label can't contain a comma, semicolon, quote, backslash, brace, dollar sign or control character."
	}
	return ""
}

// feedURLTaken reports whether another feed already has this address.
func (s *server) feedURLTaken(addr string, except int64) (bool, error) {
	list, err := s.deps.DB.ListFeeds()
	for _, f := range list {
		if f.ID != except && f.URL == addr {
			return true, nil
		}
	}
	return false, err
}

func (s *server) check(ctx context.Context, f db.Feed) int {
	n, _ := s.deps.Poller.Check(ctx, f)
	if n > 0 {
		s.deps.Kick()
	}
	return n
}

func (s *server) createFeed(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req feedRequest
	if !readJSON(w, r, &req) {
		return
	}
	if msg := checkFeedFields(&req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	addr, ok := cleanURL(req.URL)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, notAnAddr)
		return
	}
	existing, err := s.deps.DB.ListFeeds()
	if err != nil {
		s.fail(w, "listing feeds", err)
		return
	}
	if len(existing) >= maxFeeds {
		writeError(w, http.StatusBadRequest, "Agos follows up to 20 feeds.")
		return
	}
	if taken, err := s.feedURLTaken(addr, 0); err != nil {
		s.fail(w, "listing feeds", err)
		return
	} else if taken {
		writeError(w, http.StatusConflict, "That feed is already here.")
		return
	}
	f := db.Feed{Name: req.Name, URL: addr, Label: req.Label, Every: req.Every, Enabled: true, Created: s.deps.Clock().Unix()}
	if f.ID, err = s.deps.DB.CreateFeed(f); err != nil {
		s.fail(w, "saving a feed", err)
		return
	}
	// The feed is checked once before it is kept: the check needs its row, so
	// a feed that fails is taken out again.
	if _, err := s.deps.Poller.Check(r.Context(), f); err != nil {
		s.deps.DB.DeleteFeed(f.ID)
		if r.Context().Err() != nil {
			return
		}
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.deps.Kick()
	f, _, _ = s.deps.DB.GetFeed(f.ID)
	writeJSON(w, http.StatusCreated, s.feedWithItems(f))
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *server) updateFeed(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	var req feedRequest
	if !readJSON(w, r, &req) {
		return
	}
	cur, found, err := s.deps.DB.GetFeed(id)
	if err != nil {
		s.fail(w, "reading a feed", err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	if msg := checkFeedFields(&req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if strings.TrimSpace(req.URL) != "" {
		addr, ok := cleanURL(req.URL)
		if !ok {
			writeError(w, http.StatusUnprocessableEntity, notAnAddr)
			return
		}
		if taken, err := s.feedURLTaken(addr, id); err != nil {
			s.fail(w, "listing feeds", err)
			return
		} else if taken {
			writeError(w, http.StatusConflict, "That feed is already here.")
			return
		}
		cur.URL = addr
	}
	cur.Name, cur.Label, cur.Every = req.Name, req.Label, req.Every
	cur.Enabled = req.Enabled == nil || *req.Enabled
	if _, err := s.deps.DB.UpdateFeed(cur); err != nil {
		s.fail(w, "saving a feed", err)
		return
	}
	writeJSON(w, http.StatusOK, s.feedWithItems(cur))
}

// feedRemovedProblem is what a show paused because its last feed was deleted
// says, until the owner edits it.
const feedRemovedProblem = "Its feed was removed. Pick a feed to turn it back on."

func (s *server) deleteFeed(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	_, found, err := s.deps.DB.GetFeed(id)
	if err != nil {
		s.fail(w, "reading a feed", err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	// No show keeps following a feed that is gone. A show left with no feed
	// is paused and says so: an empty list means every feed, and a show is
	// never widened without the owner choosing it.
	paused := 0
	err = s.deps.DB.RemoveFeed(id, func(row db.ShowRow) (db.ShowRow, bool) {
		var sp follow.Show
		if json.Unmarshal([]byte(row.Spec), &sp) != nil {
			return row, false
		}
		kept := make([]int64, 0, len(sp.Feeds))
		for _, f := range sp.Feeds {
			if f != id {
				kept = append(kept, f)
			}
		}
		if len(kept) == len(sp.Feeds) {
			return row, false
		}
		sp.Feeds = kept
		raw, _ := json.Marshal(sp)
		row.Spec = string(raw)
		if len(kept) == 0 {
			row.Enabled, row.Problem = false, feedRemovedProblem
			paused++
		}
		return row, true
	})
	if err != nil {
		s.fail(w, "deleting a feed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"paused": paused})
}

func (s *server) checkFeed(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	f, found, err := s.deps.DB.GetFeed(id)
	if err != nil {
		s.fail(w, "reading a feed", err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	s.check(r.Context(), f)
	f, _, _ = s.deps.DB.GetFeed(id)
	writeJSON(w, http.StatusOK, s.feedWithItems(f))
}
