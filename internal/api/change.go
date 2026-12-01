package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/scgi"
)

// refused is a change the request got wrong; its text goes to the user.
type refused struct {
	status int
	text   string
}

func (e *refused) Error() string { return e.text }

func refuse(status int, format string, args ...any) error {
	return &refused{status: status, text: fmt.Sprintf(format, args...)}
}

// change makes one small change to a torrent straight away (a tracker switched
// off, a file's priority) and answers with the list it changed, read again.
// These do not go through the queue: the answer is the new list, and a change
// that could not be made is said at once, on the control that asked for it.
func (s *server) change(w http.ResponseWriter, r *http.Request, do func(ctx context.Context, c client.Client, hash string) (any, error)) {
	hash := r.PathValue("hash")
	if _, ok := s.deps.Store.Get(hash); !ok {
		writeError(w, http.StatusNotFound, "No torrent has that hash.")
		return
	}
	if s.deps.Mover.Moving(hash) {
		writeError(w, http.StatusConflict, mover.ErrMoving.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	out, err := do(ctx, s.deps.Client, hash)
	var no *refused
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.As(err, &no):
		writeError(w, no.status, no.text)
	case errors.Is(err, scgi.ErrTimeout) || errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusServiceUnavailable, "rtorrent hasn't answered. Try again in a moment.")
	case r.Context().Err() != nil:
		// The browser went away; there is nobody to answer.
	default:
		// The error can quote a tracker's address, which may hold a passkey.
		s.log().Warn("rtorrent refused a change to a torrent", "hash", hash)
		writeError(w, http.StatusBadGateway, "rtorrent couldn't make that change.")
	}
}

// saved passes over a session that could not be saved: the change is made, and
// rtorrent saves every session again on its own timer.
func (s *server) saved(hash string, err error) error {
	if errors.Is(err, client.ErrSessionSave) {
		s.log().Warn("a change was made but rtorrent could not save the session", "hash", hash)
		return nil
	}
	return err
}

const maxTrackerURL = 2000

// trackerURL checks an address someone typed for a new tracker.
func trackerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	bad := strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f })
	u, err := url.Parse(raw)
	switch {
	case raw == "":
		return "", refuse(http.StatusBadRequest, "Enter the tracker's address.")
	case len(raw) > maxTrackerURL || bad || err != nil || u.Host == "":
		return "", refuse(http.StatusBadRequest, "That isn't a tracker address. It looks like https://tracker.example/announce.")
	case u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "udp":
		return "", refuse(http.StatusBadRequest, "A tracker's address starts with http://, https:// or udp://.")
	}
	return raw, nil
}

type trackerRequest struct {
	URL     string `json:"url"`
	Enabled *bool  `json:"enabled"`
}

// addTracker adds a tracker to a torrent, in a group of its own after the
// ones it has, so it is asked when those fail.
func (s *server) addTracker(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req trackerRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.change(w, r, func(ctx context.Context, c client.Client, hash string) (any, error) {
		addr, err := trackerURL(req.URL)
		if err != nil {
			return nil, err
		}
		have, err := c.Trackers(ctx, hash)
		if err != nil {
			return nil, err
		}
		for _, t := range have {
			if t.URL == addr {
				return nil, refuse(http.StatusConflict, "This torrent already has that tracker.")
			}
		}
		if err := s.saved(hash, c.AddTracker(ctx, hash, addr)); err != nil {
			return nil, err
		}
		s.deps.Store.ForgetTracker(hash)
		return c.Trackers(ctx, hash)
	})
}

// setTracker switches one tracker on or off. The request names the tracker by
// its place and its address; if the list has changed since the page read it,
// nothing is switched.
func (s *server) setTracker(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req trackerRequest
	if !readJSON(w, r, &req) {
		return
	}
	index, perr := strconv.Atoi(r.PathValue("index"))
	s.change(w, r, func(ctx context.Context, c client.Client, hash string) (any, error) {
		if req.Enabled == nil {
			return nil, refuse(http.StatusBadRequest, "Say whether the tracker is on or off.")
		}
		tt, ok := c.(client.TrackerToggler)
		if !ok {
			return nil, refuse(http.StatusNotImplemented, "This client can't switch a tracker on or off.")
		}
		have, err := c.Trackers(ctx, hash)
		if err != nil {
			return nil, err
		}
		if perr != nil || index < 0 || index >= len(have) || have[index].URL != req.URL {
			return nil, refuse(http.StatusConflict, "The tracker list has changed. Open the tab again and retry.")
		}
		if err := s.saved(hash, tt.SetTrackerEnabled(ctx, hash, index, *req.Enabled)); err != nil {
			return nil, err
		}
		s.deps.Store.ForgetTracker(hash)
		return c.Trackers(ctx, hash)
	})
}

// maxPriorityFiles is how many files one request may name. "Every file" is
// one call to rtorrent whatever the count; a list is one call per file.
const maxPriorityFiles = 500

type priorityRequest struct {
	Indexes  []int `json:"indexes"`
	All      bool  `json:"all"`
	Priority *int  `json:"priority"`
}

// setFilePriority sets the priority of some files of a torrent, or of all of
// them: 0 skips a file, 1 is normal, 2 is high.
func (s *server) setFilePriority(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req priorityRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.change(w, r, func(ctx context.Context, c client.Client, hash string) (any, error) {
		switch {
		case req.Priority == nil || *req.Priority < client.PrioritySkip || *req.Priority > client.PriorityHigh:
			return nil, refuse(http.StatusBadRequest, "A file's priority is 0 (skip), 1 (normal) or 2 (high).")
		case req.All == (len(req.Indexes) > 0):
			return nil, refuse(http.StatusBadRequest, "Name the files, or ask for all of them.")
		case len(req.Indexes) > maxPriorityFiles:
			return nil, refuse(http.StatusBadRequest, "That is more than %d files in one request.", maxPriorityFiles)
		}
		if req.All {
			if err := s.saved(hash, c.SetAllFilePriorities(ctx, hash, *req.Priority)); err != nil {
				return nil, err
			}
			return c.Files(ctx, hash)
		}
		have, err := c.Files(ctx, hash)
		if err != nil {
			return nil, err
		}
		for _, i := range req.Indexes {
			if i < 0 || i >= len(have) {
				return nil, refuse(http.StatusConflict, "The file list has changed. Open the tab again and retry.")
			}
		}
		if err := s.saved(hash, c.SetFilePriorities(ctx, hash, req.Indexes, *req.Priority)); err != nil {
			return nil, err
		}
		return c.Files(ctx, hash)
	})
}
