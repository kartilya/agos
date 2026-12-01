package api

import (
	"net/http"
	"strconv"
	"strings"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

const (
	// feedItemsShown is how many of a feed's items one answer holds. A search
	// narrows the rest; nobody reads further down a feed than this.
	feedItemsShown = 200
	noSuchItem     = "That item is no longer listed."
)

// feedItemBody is one feed item as the interface sees it. Its link carries a
// passkey and never leaves the server: the item is asked for by id.
type feedItemBody struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	// At is the feed's date for the item, or when Agos first saw it.
	At int64 `json:"at"`
	// Taken says a torrent from this item's link was loaded before.
	Taken bool `json:"taken"`
}

// feedItems lists what a feed shows, newest first, optionally narrowed to the
// titles holding every word of ?q=.
func (s *server) feedItems(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	if _, found, err := s.deps.DB.GetFeed(id); err != nil {
		s.fail(w, "reading a feed", err)
		return
	} else if !found {
		writeError(w, http.StatusNotFound, noSuchFeed)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		q = q[:200]
	}
	items, total, err := s.deps.DB.BrowseFeedItems(id, q, feedItemsShown)
	if err != nil {
		s.fail(w, "reading feed items", err)
		return
	}
	links := make([]string, 0, len(items))
	for _, it := range items {
		if it.Link != "" {
			links = append(links, it.Link)
		}
	}
	taken, err := s.deps.DB.KnownLinks(links)
	if err != nil {
		s.fail(w, "reading grabs", err)
		return
	}
	out := make([]feedItemBody, 0, len(items))
	for _, it := range items {
		at := it.Published
		if at <= 0 {
			at = it.Seen
		}
		out = append(out, feedItemBody{ID: it.ID, Title: it.Title, At: at, Taken: taken[it.Link]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total})
}

// grabFeedItem loads one feed item's torrent because a person picked it. It
// is recorded as a grab no follow made (source "manual"), so a follow that
// watches the same episode counts it as held and takes no second copy.
func (s *server) grabFeedItem(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, noSuchItem)
		return
	}
	it, found, err := s.deps.DB.GetFeedItem(id)
	if err != nil {
		s.fail(w, "reading a feed item", err)
		return
	}
	if !found || it.Link == "" {
		writeError(w, http.StatusNotFound, noSuchItem)
		return
	}
	feed, _, err := s.deps.DB.GetFeed(it.FeedID)
	if err != nil {
		s.fail(w, "reading a feed", err)
		return
	}
	// Every reason Fetch gives is a plain one: none holds the link.
	data, name, hash, err := s.adder.Fetch(r.Context(), it.Link)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	res := s.adder.Add(r.Context(), data, name, hash, true, feed.Label, "Picked from a feed: "+feed.Name)
	if res.Outcome != adder.Added && res.Outcome != adder.AlreadyHere {
		if r.Context().Err() != nil {
			return
		}
		reason := res.Reason
		if reason == "" {
			reason = wrong
		}
		writeError(w, http.StatusUnprocessableEntity, reason)
		return
	}
	if known, kerr := s.deps.DB.KnownLinks([]string{it.Link}); kerr != nil {
		s.log().Error("reading grabs", "err", kerr)
	} else if !known[it.Link] {
		g := db.Grab{Episode: release.Parse(it.Title).Unit(), ItemID: it.ID, Link: it.Link, Hash: hash, Title: it.Title,
			At: s.deps.Clock().Unix(), State: "grabbed", Reason: "Picked from the feed by hand", Source: "manual"}
		if _, gerr := s.deps.DB.AddGrab(g); gerr != nil {
			s.log().Error("recording a grab", "err", gerr)
		}
	}
	if res.Outcome == adder.Added {
		s.deps.DB.AddActivity(db.Activity{Kind: "grabbed", Hash: hash, Name: it.Title, Detail: feed.Name + " · picked by hand"})
	}
	writeJSON(w, http.StatusOK, map[string]string{"outcome": res.Outcome, "hash": strings.ToUpper(hash), "name": res.Name})
}
