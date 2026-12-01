package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/xmlrpc"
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
		if s.deps.Mover.Moving(hash) {
			writeError(w, http.StatusConflict, mover.ErrMoving.Error())
			return
		}
		switch req.Kind {
		case "label":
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
			writeError(w, http.StatusBadRequest, err.Error())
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
	c := s.deps.RT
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
			if s.deps.Stuck != nil && s.deps.Stuck.Retry(t.Hash) {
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

// isNoSuchTorrent reports whether err is rtorrent's fault for a hash it does
// not know; see rt.IsNoSuchTorrent for the wording.
func isNoSuchTorrent(err error) bool { return rt.IsNoSuchTorrent(err) }

const (
	startingMessage = "Agos hasn't finished starting; try again in a moment."
	sharedMessage   = "Other torrents keep files in the same folder, so Agos won't delete it. Remove the torrent without its data."
)

// filesLeftError is a removal that got as far as erasing the torrent but not as
// far as deleting its files. It stays a timeout (if err is one) so the queue
// keeps retrying, and says where the files are if the queue gives up.
type filesLeftError struct {
	path string
	err  error
}

func (e *filesLeftError) Error() string {
	return fmt.Sprintf("The torrent was removed, but its files were left at %s: %s", e.path, faultText(e.err))
}

func (e *filesLeftError) Unwrap() error { return e.err }

// GiveUpMessage is what the queue shows when it stops retrying a timeout.
func (e *filesLeftError) GiveUpMessage() string {
	return fmt.Sprintf("The torrent was removed, but rtorrent didn't answer when asked to delete its files, so they are still at %s.", e.path)
}

// keptError is a removal with data that stopped before it changed anything:
// the torrent is still in rtorrent (or was already gone) and no file was
// deleted. msg says why and where the files are. A timeout stays a timeout so
// the queue retries.
type keptError struct {
	msg string
	err error // the timeout, if it is one
}

func (e *keptError) Error() string { return e.msg }
func (e *keptError) Unwrap() error { return e.err }

// GiveUpMessage is what the queue shows when it stops retrying a timeout.
func (e *keptError) GiveUpMessage() string { return e.msg }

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
	var files string
	if withData {
		var err error
		if files, err = s.checkDataPath(t, all); err != nil {
			return queue.Action{}, err
		}
	}
	c := s.deps.RT
	label := "Remove " + t.Name
	if withData {
		label += " and its files"
	}
	// How far earlier runs of this action got; the queue reruns one that
	// timed out.
	checked, eraseTried := false, false
	return queue.Action{Kind: "remove", Hash: t.Hash, Label: label, Do: func(ctx context.Context) error {
		if withData && !checked {
			if err := s.recheckDataPath(ctx, t, files); err != nil {
				return err
			}
			checked = true
		}
		if err := c.Stop(ctx, t.Hash); err != nil {
			if !isNoSuchTorrent(err) {
				return err
			}
			if withData && !eraseTried {
				return &keptError{msg: fmt.Sprintf("%s was no longer in rtorrent, so Agos deleted nothing. Its files may still be at %s.", quote(t.Name), files)}
			}
		}
		eraseTried = true
		if err := c.Erase(ctx, t.Hash); err != nil && !isNoSuchTorrent(err) {
			return err
		}
		s.adder.Forget(t.Hash)                // a deliberate remove and re-add must load again
		s.deps.Store.SetMoving(t.Hash, false) // a removed torrent must not keep a moving mark
		detail := "files kept"
		if withData {
			// The store may have changed since the request was accepted.
			if sharesFolder(files, t.Hash, s.deps.Store.Snapshot().Torrents) {
				return &filesLeftError{path: files, err: errors.New(sharedMessage)}
			}
			if err := c.RemoveTree(ctx, files); err != nil {
				return &filesLeftError{path: files, err: err}
			}
			detail = "files deleted"
		}
		s.record("removed", t, detail+by)
		return nil
	}}, nil
}

func faultText(err error) string {
	var f *xmlrpc.Fault
	if errors.As(err, &f) {
		return f.Message
	}
	return err.Error()
}

// sharesFolder reports whether any torrent other than hash keeps files at,
// inside or around the path (see client.SharedFolder).
func sharesFolder(files, hash string, all []client.Torrent) bool {
	return client.SharedFolder(files, hash, all)
}

// checkDataPath returns the cleaned path to delete for a torrent, or says why
// Agos won't. It must wait until the default download folder is protected; the
// path must be absolute, must not be a protected path, must lie strictly
// inside the folder the torrent was saved in, and must not be shared with any
// other torrent.
func (s *server) checkDataPath(t client.Torrent, all []client.Torrent) (string, error) {
	refuse := func(why string) (string, error) {
		return "", fmt.Errorf("Agos won't delete the files of %s: %s.", quote(t.Name), why)
	}
	if !s.deps.RT.DefaultProtected() {
		// main protects the default folder as soon as rtorrent names it; until
		// then a torrent saved in that folder could not be told apart. The
		// mover's folders are protected earlier, so the list being non-empty
		// says nothing about this.
		return "", errors.New(startingMessage)
	}
	switch {
	case t.DataPath() == "":
		return refuse("rtorrent doesn't say where they are")
	case !path.IsAbs(t.DataPath()):
		return refuse("their location isn't a full path")
	}
	// The mover's rule too: the path must be named after the torrent, in the
	// folder it was saved in. Otherwise it may be a folder of other files.
	files, err := t.OwnDataPath()
	switch {
	case errors.Is(err, client.ErrNotNamed):
		p := path.Clean(t.DataPath())
		return "", fmt.Errorf("Agos won't delete the files of %s: rtorrent says they are %s, which isn't named after the torrent, so it may hold other files. Nothing was removed; the files are still at %s.", quote(t.Name), p, p)
	case err != nil:
		return refuse("they are not inside the folder it was saved in")
	}
	for _, p := range s.deps.RT.Protected() {
		if files == p {
			return refuse("that location is a folder Agos never deletes")
		}
	}
	if parent := path.Dir(files); parent == "/" {
		return refuse("the folder it was saved in is unknown")
	}
	if sharesFolder(files, t.Hash, all) {
		return "", errors.New(sharedMessage)
	}
	return files, nil
}

// recheckDataPath runs as a remove with data starts, before anything is
// changed. Actions queued ahead of it (a move of the same torrent) may have
// changed where its files are, so it reads rtorrent's list again and checks
// the path the request accepted against the path now. Any difference, or a
// path no longer safe, stops the removal with the torrent kept and nothing
// deleted. A torrent no longer listed is left to the stop, which tells.
func (s *server) recheckDataPath(ctx context.Context, t client.Torrent, accepted string) error {
	s.deps.Store.Poll(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	snap := s.deps.Store.Snapshot()
	if !snap.RtOK {
		return &keptError{err: scgi.ErrTimeout, msg: fmt.Sprintf("rtorrent didn't answer when Agos checked where the files of %s are, so nothing was removed. They were at %s.", quote(t.Name), accepted)}
	}
	cur, ok := s.deps.Store.Get(t.Hash)
	if !ok {
		return nil
	}
	now, err := s.checkDataPath(cur, snap.Torrents)
	if err != nil {
		return &keptError{msg: err.Error() + " The torrent wasn't removed."}
	}
	if now != accepted {
		return &keptError{msg: fmt.Sprintf("The files of %s moved to %s after you asked to remove them, so Agos deleted nothing and kept the torrent. Ask again to remove it with its files.", quote(t.Name), now)}
	}
	return nil
}
