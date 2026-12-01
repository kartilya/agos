package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/queue"
)

const maxActionHashes = 5000

type actionRequest struct {
	Kind     string   `json:"kind"`
	Hashes   []string `json:"hashes"`
	Label    *string  `json:"label"`
	Dir      *string  `json:"dir"`   // for moveTo
	Token    *string  `json:"token"` // for undo
	WithData bool     `json:"withData"`
}

var actionKinds = map[string]bool{"start": true, "stop": true, "recheck": true, "label": true, "remove": true, "undo": true, "moveTo": true, "retry": true, "announce": true}

// quote shortens text a user sent before it goes into a message.
func quote(s string) string {
	if len(s) > 60 {
		s = s[:60] + "..."
	}
	return fmt.Sprintf("%q", s)
}

// actions validates the whole request, then queues one action per torrent.
// Nothing is queued unless everything is valid.
func (s *server) actions(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req actionRequest
	if !readJSON(w, r, &req) {
		return
	}
	switch {
	case req.Kind == "":
		writeError(w, http.StatusBadRequest, "Say what to do: the request has no kind.")
		return
	case !actionKinds[req.Kind]:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Agos can't %s torrents.", quote(req.Kind)))
		return
	case req.Kind == "undo":
		s.undo(w, req)
		return
	case len(req.Hashes) == 0:
		writeError(w, http.StatusBadRequest, "Choose at least one torrent.")
		return
	case len(req.Hashes) > maxActionHashes:
		writeError(w, http.StatusBadRequest, "That is too many torrents at once: 5000 at most.")
		return
	case req.Kind == "label" && req.Label == nil:
		writeError(w, http.StatusBadRequest, "Say which label to set. An empty label clears it.")
		return
	case req.Kind == "moveTo" && (req.Dir == nil || *req.Dir == ""):
		writeError(w, http.StatusBadRequest, "Say which folder to move to.")
		return
	}

	// Moving files is the mover's work, which not every client has.
	if (req.Kind == "moveTo" || req.Kind == "retry") && !s.moverOn() {
		s.notAvailable(w)
		return
	}

	// One look at every torrent serves the whole batch; asking per hash would
	// sort the list thousands of times.
	var all []client.Torrent
	if req.Kind == "remove" && req.WithData {
		all = s.deps.Store.Snapshot().Torrents
	}
	seen := map[string]bool{}
	var hashes []string // for kinds the mover queues itself
	retryDirs := map[string]string{}
	var actions []queue.Action
	for _, hash := range req.Hashes {
		if seen[hash] {
			continue
		}
		seen[hash] = true
		t, ok := s.deps.Store.Get(hash)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("No torrent has the hash %s.", quote(hash)))
			return
		}
		// A torrent whose files are being moved can't be changed: it is
		// stopped, and its data is in two places.
		if s.moving(hash) {
			writeError(w, http.StatusConflict, mover.ErrMoving.Error())
			return
		}
		switch req.Kind {
		case "label":
			if !s.moverOn() {
				break // a plain change to the label, as for any other action
			}
			hashes = append(hashes, hash)
			continue
		case "moveTo":
			if err := s.deps.Mover.CheckMove(hash, *req.Dir); err != nil {
				s.moverError(w, err)
				return
			}
			hashes = append(hashes, hash)
			continue
		case "retry":
			// Run again the move the problem is about: to the folder the
			// torrent's label gives.
			dest, ok, why := mover.Destination(t.Label, s.deps.Mover.Settings())
			if !ok {
				writeError(w, http.StatusBadRequest, why)
				return
			}
			if err := s.deps.Mover.CheckMove(hash, dest); err != nil {
				s.moverError(w, err)
				return
			}
			retryDirs[hash] = dest
			hashes = append(hashes, hash)
			continue
		}
		a, err := s.action(req, t, all)
		if err != nil {
			writeError(w, http.StatusBadRequest, userText(err))
			return
		}
		actions = append(actions, a)
	}

	ids := make([]string, 0, len(actions)+len(hashes))
	for _, a := range actions {
		ids = append(ids, s.deps.Queue.Enqueue(a))
	}
	out := map[string]any{}
	switch req.Kind {
	case "label":
		if !s.moverOn() {
			break
		}
		tokens := map[string]string{}
		for _, h := range hashes {
			tok, id, err := s.deps.Mover.RelabelID(h, *req.Label)
			if err != nil {
				s.moverError(w, err)
				return
			}
			tokens[h] = tok
			ids = append(ids, id)
		}
		out["undoTokens"] = tokens
		if len(hashes) == 1 {
			out["undoToken"] = tokens[hashes[0]]
		}
	case "moveTo":
		for _, h := range hashes {
			id, err := s.deps.Mover.MoveToID(h, *req.Dir)
			if err != nil {
				s.moverError(w, err)
				return
			}
			ids = append(ids, id)
		}
	case "retry":
		for _, h := range hashes {
			id, err := s.deps.Mover.MoveToID(h, retryDirs[h])
			if err != nil {
				s.moverError(w, err)
				return
			}
			ids = append(ids, id)
		}
	}
	out["ids"] = ids
	writeJSON(w, http.StatusAccepted, out)
}

// undo reverses a label change made in the last ten minutes.
func (s *server) undo(w http.ResponseWriter, req actionRequest) {
	if !s.moverOn() {
		s.notAvailable(w)
		return
	}
	if req.Token == nil || *req.Token == "" {
		writeError(w, http.StatusBadRequest, "Say which change to undo.")
		return
	}
	id, err := s.deps.Mover.UndoID(*req.Token)
	if err != nil {
		s.moverError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ids": []string{id}})
}

// moverError answers a request the mover refused.
func (s *server) moverError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mover.ErrMoving):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, mover.ErrUnknownUndo), errors.Is(err, mover.ErrNoTorrent):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func (s *server) action(req actionRequest, t client.Torrent, all []client.Torrent) (queue.Action, error) {
	a := queue.Action{Kind: req.Kind, Hash: t.Hash}
	c := s.deps.Client
	switch req.Kind {
	case "start":
		a.Label = "Start " + t.Name
		a.Do = func(ctx context.Context) error { return c.Start(ctx, t.Hash) }
	case "stop":
		a.Label = "Stop " + t.Name
		a.Do = func(ctx context.Context) error { return c.Stop(ctx, t.Hash) }
	case "recheck":
		a.Label = "Recheck " + t.Name
		a.Do = func(ctx context.Context) error {
			// A check that sits queued ignores a second request for one: it has to
			// be taken out of the queue and put back, which the watcher does.
			if s.deps.Stuck != nil && c.Capabilities().Unstick && s.deps.Stuck.Retry(t.Hash) {
				return nil
			}
			return c.Recheck(ctx, t.Hash)
		}
	case "announce":
		a.Label = "Ask the trackers about " + t.Name
		a.Do = func(ctx context.Context) error { return c.Announce(ctx, t.Hash) }
	case "label":
		label := *req.Label
		a.Label = "Label " + t.Name
		a.Do = func(ctx context.Context) error {
			if err := c.SetLabel(ctx, t.Hash, label); err != nil {
				return err
			}
			s.record("labelled", t, label)
			return nil
		}
	case "remove":
		return s.removeActionAmong(t, req.WithData, all, "")
	}
	return a, nil
}

// record writes an activity row. It runs after the work succeeded, so a
// failure to write it is logged, not turned into a failed action.
func (s *server) record(kind string, t client.Torrent, detail string) {
	_, err := s.deps.DB.AddActivity(db.Activity{At: s.deps.Clock().Unix(), Kind: kind, Hash: t.Hash, Name: t.Name, Detail: detail})
	if err != nil {
		s.log().Error("writing activity", "kind", kind, "hash", t.Hash, "err", err)
	}
}

const startingMessage = client.StartingMessage

// userText is the sentence an error carries for the person, or its text.
func userText(err error) string {
	var u client.UserText
	if errors.As(err, &u) {
		return u.UserText()
	}
	return err.Error()
}

// removeAction is removeActionAmong with the torrents as they are now.
func (s *server) removeAction(t client.Torrent, withData bool) (queue.Action, error) {
	var all []client.Torrent
	if withData {
		all = s.deps.Store.Snapshot().Torrents
	}
	return s.removeActionAmong(t, withData, all, "")
}

// removeAction stops and erases the torrent and, with withData, deletes its
// files. The action may run more than once, because the queue retries one that
// timed out and rtorrent may already have done part of it, so every step
// accepts having been done: a torrent rtorrent no longer knows counts as
// stopped and erased, so a retry goes straight on to the delete, and rm -rf of
// a missing path is not an error.
//
// With withData the files' path is the one in the store now, checked now
// against every other torrent in all: an unsafe one is refused before anything
// is queued. When the action runs, before it changes anything, it reads the
// list again and checks the path afresh: a move queued ahead of it may have
// put the files elsewhere, and then nothing is removed. The sharing check runs
// once more just before the delete. If the torrent is already gone from
// rtorrent when the action first stops it, nothing points at its files any
// more, so nothing is deleted.
//
// by is added to the activity detail, such as `, by the rule "Old TV"`; ""
// for a removal the person asked for directly.
func (s *server) removeActionAmong(t client.Torrent, withData bool, all []client.Torrent, by string) (queue.Action, error) {
	c := s.deps.Client
	erased := func() {
		s.adder.Forget(t.Hash)                // a deliberate remove and re-add must load again
		s.deps.Store.SetMoving(t.Hash, false) // a removed torrent must not keep a moving mark
	}
	run := func(ctx context.Context) error { // a client with no plan: one call does it all
		if err := c.Remove(ctx, t.Hash, withData); err != nil {
			return err
		}
		erased()
		return nil
	}
	if planner, ok := any(c).(client.RemovePlanner); ok {
		plan, err := planner.PlanRemove(t, withData, all)
		if err != nil {
			return queue.Action{}, err
		}
		plan.OnErased(erased)
		run = plan.Run
	}
	label := "Remove " + t.Name
	if withData {
		label += " and its files"
	}
	return queue.Action{Kind: "remove", Hash: t.Hash, Label: label, Do: func(ctx context.Context) error {
		if err := run(ctx); err != nil {
			return err
		}
		detail := "files kept"
		if withData {
			detail = "files deleted"
		}
		s.record("removed", t, detail+by)
		return nil
	}}, nil
}
