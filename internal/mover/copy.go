package mover

import (
	"context"
	"encoding/json"
	"time"

	"getagos.app/agos/internal/client"
)

// The cross-disk path: stop, copy, check the copy against the original, switch
// rtorrent over, and only then delete the original.

// saveRow writes the crash row: how the move began, for a restart to undo.
// A row from an earlier attempt at the same move already says how it began and
// is kept. A row for another source or destination (a move that died, then
// asked for somewhere else) describes the wrong move: it is replaced, but if
// it says the torrent was running and the torrent is stopped now, that stop
// was probably the dead move's, so "running" is carried over.
func (j *job) saveRow() error {
	key := rowPrefix + j.hash
	if old, ok, err := j.m.db.Get(key); err != nil {
		return err
	} else if ok {
		var row moveRow
		if json.Unmarshal([]byte(old), &row) == nil && row.Dest == j.dest && row.Src == j.sp.src {
			return nil
		}
		if row.Active && !j.t.Active {
			j.active = true
		}
	}
	raw, _ := json.Marshal(moveRow{Active: j.active, Src: j.sp.src, Dest: j.dest})
	return j.m.db.Set(key, string(raw))
}

func (j *job) clearRow() {
	if err := j.m.db.DeleteSetting(rowPrefix + j.hash); err != nil {
		j.m.log.Error("mover: clearing a move row", "hash", j.hash, "err", err)
	}
}

// stepCross moves across disks. The torrent is already stopped and closed:
// copy, check the copy against the original, switch rtorrent over, and only
// then delete the original.
func (j *job) stepCross(ctx context.Context) error {
	c := j.m.c
	if !j.statsOK {
		n, b, err := c.TreeStats(ctx, j.sp.src)
		if err != nil {
			return err
		}
		_, free, err := c.DiskUsage(ctx, j.dest)
		if err != nil {
			return err
		}
		if free < b {
			return fail("There isn't enough room in %s for this torrent.", j.dest)
		}
		j.srcFiles, j.srcBytes, j.statsOK = n, b, true
	}
	if !j.stagingReady {
		j.copyTried = true // from here on a failure must clear the staging folder
		there, err := c.Exists(ctx, j.staging())
		if err != nil {
			return err
		}
		if there { // left by a run that died
			if err := c.RemoveTree(ctx, j.staging()); err != nil {
				return err
			}
		}
		if err := c.MkdirAll(ctx, j.staging()); err != nil {
			return err
		}
		j.stagingReady = true
	}
	if !j.copyStarted {
		j.copyTried = true
		started := false
		if there, err := c.Exists(ctx, j.copyRoot()); err != nil {
			return err
		} else if there {
			started = true // an earlier attempt's copy is under way
		}
		if !started {
			if err := c.CopyTree(ctx, j.sp.src, j.copyRoot(), j.marker()); err != nil {
				return err
			}
		}
		j.copyStarted = true
	}
	if err := j.waitForCopy(ctx); err != nil {
		return err
	}
	if !j.renamed {
		if err := j.rename(ctx, j.copyRoot(), j.final()); err != nil {
			return err
		}
		j.renamed = true
	}
	if !j.dirSet {
		if err := j.setDirectory(ctx, j.dest); err != nil {
			return err
		}
		j.dirSet = true
	}
	// From here the torrent points at the copy. Nothing below is a failure of
	// the move; what can't be finished is reported as a note.
	return j.finishCross(ctx)
}

// waitForCopy polls until the copy is known to be good: the success marker is
// there (the copy command writes it only if cp exited 0) and the copy has the
// same number of files and bytes as the original. A marker with a copy that
// doesn't match is a failed copy at once. Otherwise the copy is still running
// or has died: a round in which the file count and bytes grew counts as
// progress, and so does nothing else; after stall idle rounds it is a failed
// copy. A call to rtorrent that times out is a round with no progress, never
// the end of the wait: the copy has no deadline of its own, and rtorrent being
// slow to answer says nothing about it.
func (j *job) waitForCopy(ctx context.Context) error {
	for !j.copyDone {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(j.m.poll):
		}
		if err := j.pollCopy(ctx); err != nil {
			return err
		}
		if !j.copyDone && j.idle >= j.m.stall {
			return fail("The copy to %s didn't finish, so the files were left where they were.", j.dest)
		}
	}
	return nil
}

// pollCopy looks at the copy once. It returns an error only for a failed copy,
// the end of ctx, or a reply rtorrent gave that isn't a timeout.
func (j *job) pollCopy(ctx context.Context) error {
	c := j.m.c
	miss := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if isTimeout(err) {
			j.idle++ // no progress seen this round
			return nil
		}
		return err
	}
	// The marker is read first: the copy command writes it after cp exits, so
	// stats read after it are the copy's final ones. Read the other way round,
	// a copy that ends between the two reads would look finished but short.
	ended, err := c.Exists(ctx, j.marker())
	if err != nil {
		return miss(err)
	}
	there, err := c.Exists(ctx, j.copyRoot())
	if err != nil {
		return miss(err)
	}
	if !there {
		j.idle++
		return nil
	}
	n, b, err := c.TreeStats(ctx, j.copyRoot())
	if err != nil {
		if isTimeout(err) || ctx.Err() != nil {
			return miss(err)
		}
		n, b = -1, -1 // unreadable: counts as no progress
	}
	switch {
	case ended && n == j.srcFiles && b == j.srcBytes:
		j.copyDone = true
	case ended:
		return fail("The copy to %s didn't match the original, so the files were left where they were.", j.dest)
	case n != j.lastFiles || b != j.lastBytes:
		j.idle = 0
	default:
		j.idle++
	}
	j.lastFiles, j.lastBytes = n, b
	return nil
}

// finishCross deletes the original, tidies the staging folder and starts the
// torrent again.
func (j *job) finishCross(ctx context.Context) error {
	c := j.m.c
	if !j.srcGone {
		if why := j.mayRemoveSource(); why != "" {
			j.note = "The files were copied, but the original was left at " + j.sp.src + ": " + why
			j.srcGone = true
		} else {
			if err := c.RemoveTree(ctx, j.sp.src); err != nil {
				if isTimeout(err) || ctx.Err() != nil {
					return err
				}
				j.m.log.Warn("mover: could not delete the original", "path", j.sp.src, "err", err)
				j.note = "The files were copied, but the original at " + j.sp.src + " couldn't be deleted."
			}
			j.srcGone = true
		}
	}
	if !j.stagingGone {
		if err := c.RemoveTree(ctx, j.staging()); err != nil {
			if isTimeout(err) || ctx.Err() != nil {
				return err
			}
			j.m.log.Warn("mover: could not delete the staging folder", "path", j.staging(), "err", err)
		}
		j.stagingGone = true
	}
	if err := j.startAgain(ctx); err != nil {
		return err
	}
	return nil
}

// mayRemoveSource says, in words, why the original must not be deleted, or ""
// if it may: it must not be, or hold, the download folder, the base folder,
// any folder the mover moves into, any protected path or another torrent's
// files.
func (j *job) mayRemoveSource() string {
	m := j.m
	src := j.sp.src
	guard := append([]string{j.dest}, m.c.Protected()...)
	m.mu.Lock()
	if m.dir != "" {
		guard = append(guard, m.dir)
	}
	m.mu.Unlock()
	s := m.Settings()
	if s.Base != "" {
		guard = append(guard, s.Base)
	}
	for _, d := range s.Overrides {
		guard = append(guard, d)
	}
	for _, g := range guard {
		if g != "" && contains(src, g) {
			return "it is, or holds, a folder Agos never deletes."
		}
	}
	if client.SharedFolder(src, j.hash, m.st.Snapshot().Torrents) {
		return "other torrents keep files there."
	}
	return ""
}
