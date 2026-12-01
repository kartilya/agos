package mover

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path"
	"strings"

	"getagos.app/agos/internal/queue"
)

// Relabel changes a torrent's label and, if the mover is on and the torrent
// is finished, moves it to the new label's folder: from the download folder,
// or from the folder of its old label. Anywhere else only the label changes.
// It returns a token for Undo, valid for ten minutes, at once; the work
// happens in the queue.
func (m *Mover) Relabel(hash, label string) (undoToken string, err error) {
	tok, _, err := m.RelabelID(hash, label)
	return tok, err
}

// RelabelID is Relabel that also returns the id of the queued action.
func (m *Mover) RelabelID(hash, label string) (undoToken, actionID string, err error) {
	t, ok := m.st.Get(hash)
	switch {
	case !ok:
		return "", "", ErrNoTorrent
	case m.Moving(hash):
		return "", "", ErrMoving
	}
	tok, err := newToken()
	if err != nil {
		return "", "", err
	}
	e := &undoEntry{hash: hash, oldLabel: t.Label, at: m.now()}
	m.mu.Lock()
	m.purgeUndo()
	m.undo[tok] = e
	m.mu.Unlock()

	var labelled bool
	var j *job
	var decided bool
	id := m.q.Enqueue(queue.Action{Kind: "label", Hash: hash, Label: "Label " + t.Name, Do: func(ctx context.Context) error {
		if !labelled {
			if err := m.c.SetLabel(ctx, hash, label); err != nil {
				return m.settle(ctx, err, func() {})
			}
			labelled = true
			m.activity("labelled", t, label)
		}
		if !decided {
			dest, move, err := m.relabelTarget(ctx, hash, e.oldLabel, label)
			if err != nil {
				return m.settle(ctx, err, func() {})
			}
			decided = true
			if move {
				j = m.newJob(hash, dest)
			}
		}
		if j == nil {
			return nil
		}
		err := j.run(ctx)
		if err == nil && j.moved {
			m.mu.Lock()
			e.moved, e.from, e.to = true, j.from, j.dest
			m.mu.Unlock()
		}
		return m.settle(ctx, err, func() {})
	}})
	return tok, id, nil
}

// relabelTarget decides, when the action runs, whether the new label moves the
// torrent, and where to.
func (m *Mover) relabelTarget(ctx context.Context, hash, oldLabel, newLabel string) (dest string, move bool, err error) {
	s := m.Settings()
	if !s.Enabled {
		return "", false, nil
	}
	dir, err := m.ensureDir(ctx)
	if err != nil {
		return "", false, err
	}
	cur, ok := m.st.Get(hash)
	if !ok || !cur.Complete || cur.Hashing {
		return "", false, nil
	}
	dest, ok, _ = Destination(newLabel, s)
	if !ok {
		return "", false, nil
	}
	m.refresh(ctx)
	cur, ok = m.st.Get(hash)
	if !ok || !cur.Complete || cur.Hashing {
		return "", false, nil
	}
	parent := path.Clean(cur.ParentDir())
	oldDest, oldOK, _ := Destination(oldLabel, s)
	if (parent == dir || (oldOK && parent == oldDest)) && dest != parent {
		return dest, true, nil
	}
	return "", false, nil
}

// Undo puts back the label a Relabel changed and, if that Relabel moved the
// torrent, moves it back. The reverse is queued behind the forward change, so
// an undo asked for before the forward move has run cancels its effect
// instead of racing it.
func (m *Mover) Undo(token string) error {
	_, err := m.UndoID(token)
	return err
}

// UndoID is Undo that also returns the id of the queued action.
func (m *Mover) UndoID(token string) (actionID string, err error) {
	m.mu.Lock()
	m.purgeUndo()
	e, ok := m.undo[token]
	delete(m.undo, token)
	m.mu.Unlock()
	if !ok {
		return "", ErrUnknownUndo
	}
	t, _ := m.st.Get(e.hash)
	var labelled bool
	var j *job
	var decided bool
	id := m.q.Enqueue(queue.Action{Kind: "undo", Hash: e.hash, Label: "Undo the label change on " + t.Name, Do: func(ctx context.Context) error {
		if !labelled {
			if err := m.c.SetLabel(ctx, e.hash, e.oldLabel); err != nil {
				return m.settle(ctx, err, func() {})
			}
			labelled = true
			m.activity("labelled", t, e.oldLabel)
		}
		if !decided {
			decided = true
			m.refresh(ctx)
			m.mu.Lock()
			moved, from, to := e.moved, e.from, e.to
			m.mu.Unlock()
			// Only move it back if it is still where the forward move left it.
			if cur, ok := m.st.Get(e.hash); moved && ok && path.Clean(cur.ParentDir()) == to {
				j = m.newJob(e.hash, from)
			}
		}
		if j == nil {
			return nil
		}
		return m.settle(ctx, j.run(ctx), func() {})
	}})
	return id, nil
}

// purgeUndo drops expired tokens. Callers hold m.mu.
func (m *Mover) purgeUndo() {
	for tok, e := range m.undo {
		if m.now().Sub(e.at) > undoWindow {
			delete(m.undo, tok)
		}
	}
}

func newToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// CheckMove says whether MoveTo would accept the request, without queueing.
func (m *Mover) CheckMove(hash, dir string) error {
	t, ok := m.st.Get(hash)
	if !ok {
		return ErrNoTorrent
	}
	if m.Moving(hash) {
		return ErrMoving
	}
	if !t.Complete || t.Hashing {
		return errors.New("Wait until the torrent has finished before moving it.")
	}
	for _, seg := range strings.Split(dir, "/") {
		if seg == ".." || seg == "." {
			return errors.New("The folder must be a full path with no . or .. in it.")
		}
	}
	dest, ok := cleanAbs(dir)
	if !ok {
		return errors.New("The folder must be a full path, such as /data/media/Movies.")
	}
	_, err := m.plan(t, dest, m.st.Snapshot().Torrents)
	return err
}

// MoveTo moves a torrent's data to a folder the user chose. It is an explicit
// request, so it works whether or not the mover is switched on.
func (m *Mover) MoveTo(hash, dir string) error {
	_, err := m.MoveToID(hash, dir)
	return err
}

// MoveToID is MoveTo that also returns the id of the queued action.
func (m *Mover) MoveToID(hash, dir string) (actionID string, err error) {
	if err := m.CheckMove(hash, dir); err != nil {
		return "", err
	}
	dest, _ := cleanAbs(dir)
	t, _ := m.st.Get(hash)
	var j *job
	id := m.q.Enqueue(queue.Action{Kind: "moveTo", Hash: hash, Label: "Move " + t.Name, Do: func(ctx context.Context) error {
		if j == nil {
			j = m.newJob(hash, dest)
		}
		return m.settle(ctx, j.run(ctx), func() {})
	}})
	return id, nil
}
