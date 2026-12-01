package mover

import (
	"context"
	"errors"
	"path"
	"strings"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt"
)

// reconcile is the one clean-up for a move that did not finish: after a
// failure, after the queue gave up, and after a restart. It never assumes how
// far the move got. It reads the facts (is there data at the old place, at the
// new place, and where does rtorrent say the torrent points), then makes the
// torrent and the data agree and starts the torrent if it was running.
//
// The files are never moved back by it, and a verified copy is never deleted:
// the data stays wherever it is and the pointer follows.

type outcome int

const (
	// outBack: the data is at the old place and the torrent points there.
	outBack outcome = iota
	// outMoved: the data is at the new place and the torrent points there.
	outMoved
	// outHeld: the facts could not be read or contradict each other. Nothing
	// was changed after that, and the torrent is left stopped.
	outHeld
	// outGone: rtorrent no longer has the torrent; nothing was pointed anywhere.
	outGone
)

// recon says what to reconcile.
type recon struct {
	hash      string
	src, dest string
	multi     bool
	start     bool // start the torrent when it is settled
	verified  bool // this run's own rename, confirmed, put the files at the new place
	gone      bool // rtorrent no longer has the torrent: only the half-made copy is cleared
}

// verdict is what reconcile found and did.
type verdict struct {
	out outcome
	why string // plain words for what is wrong when it is not done
	// startFailed: data and pointer agree, but the torrent could not be started.
	startFailed bool
	// bothThere: data exists at the old and the new place.
	bothThere bool
	// stagingLeft: the half-made copy could not be removed.
	stagingLeft bool
	notes       []string // what is left where; the person's to remove
}

// done is true when the move is settled: nothing is left for another try.
func (v verdict) done() bool { return v.out != outHeld && !v.startFailed }

func (v verdict) text() string { return sentences(v.notes...) }

// sentences joins sentences with one space, ending each with a full stop if it
// has no punctuation, so two are never run together.
func sentences(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) < 2 {
		return strings.Join(out, "")
	}
	for i, p := range out {
		if !strings.ContainsAny(p[len(p)-1:], ".!?:") {
			out[i] = p + "."
		}
	}
	return strings.Join(out, " ")
}

// both is the neutral words for files at both places when this run can't vouch
// for either: nothing is called a copy, and nothing is suggested for removal
// until the person has looked.
func both(src, final string) string {
	return "There are files at " + src + " and at " + final + ". Agos left both alone; check which is complete before removing either."
}

// reconcile returns an error only for a timeout or the end of ctx, so that
// the caller can try again; everything else is part of the verdict.
func (m *Mover) reconcile(ctx context.Context, r recon) (verdict, error) {
	name, parent := path.Base(r.src), path.Dir(r.src)
	final := path.Join(r.dest, name)
	staging := path.Join(r.dest, stagingPrefix+r.hash)
	var v verdict
	// ask turns an error from rtorrent into a verdict, except a timeout.
	ask := func(what string, err error) (verdict, error) {
		if ctx.Err() != nil {
			return v, ctx.Err()
		}
		if isTimeout(err) {
			return v, err
		}
		m.log.Warn("mover: reconcile could not ask", "hash", r.hash, "what", what, "err", err)
		v.out, v.why = outHeld, "Agos couldn't check "+what+", so the torrent was left stopped."
		return v, nil
	}
	if r.gone {
		if err := m.dropStaging(ctx, staging, &v); err != nil {
			return ask("the copy folder", err)
		}
		v.out = outGone
		return v, nil
	}
	srcThere, err := m.c.Exists(ctx, r.src)
	if err != nil {
		return ask("where the files are", err)
	}
	finalThere, err := m.c.Exists(ctx, final)
	if err != nil {
		return ask("where the files are", err)
	}
	dir, err := m.c.Directory(ctx, r.hash)
	if err != nil {
		return ask("which folder rtorrent has the torrent in", err)
	}
	at := client.DataPathFrom(dir, name, r.multi)
	pointsSrc, pointsFinal := at == r.src, at == final

	v.bothThere = srcThere && finalThere
	// Where the data is, and which folder the torrent must point at for it.
	var dataAt, pointTo string
	switch {
	case srcThere && !finalThere:
		dataAt, pointTo = r.src, parent
	case !srcThere && finalThere:
		dataAt, pointTo = final, r.dest
	case srcThere && finalThere:
		// Both exist: a copy was verified and renamed into place. The torrent
		// decides which one it is using; the other is left alone.
		switch {
		case pointsFinal:
			dataAt, pointTo = final, r.dest
		case pointsSrc:
			dataAt, pointTo = r.src, parent
		default:
			v.out, v.why = outHeld, "The files are in both "+parent+" and "+r.dest+" and rtorrent points at neither, so the torrent was left stopped."
			return v, nil
		}
	default:
		v.out, v.why = outHeld, "Agos couldn't find the files in "+parent+" or in "+r.dest+", so the torrent was left stopped."
		return v, nil
	}
	if !pointsSrc && !pointsFinal {
		v.out, v.why = outHeld, "rtorrent has the torrent in "+dir+", which is neither "+parent+" nor "+r.dest+", so it was left stopped."
		return v, nil
	}

	// The half-made copy goes (a finished one is already renamed out of it).
	if err := m.dropStaging(ctx, staging, &v); err != nil {
		return ask("the copy folder", err)
	}

	// Make the pointer follow the data. rtorrent only changes the directory
	// of a closed download.
	if (dataAt == r.src) != pointsSrc {
		if err := m.c.Stop(ctx, r.hash); err != nil {
			return ask("how to stop the torrent", err)
		}
		err := m.c.SetDirectory(ctx, r.hash, pointTo)
		if errors.Is(err, rt.ErrSessionSave) {
			err = nil
		}
		if err != nil {
			if isTimeout(err) || ctx.Err() != nil {
				return ask("the torrent's folder", err)
			}
			v.out, v.why = outHeld, "The files are in "+path.Dir(dataAt)+" but rtorrent still has the torrent in "+dir+", so it was left stopped."
			return v, nil
		}
	}
	if dataAt == r.src {
		v.out = outBack
		if finalThere {
			if r.verified {
				v.notes = append(v.notes, "A copy of the files is also at "+final+"; remove it yourself if you don't need it.")
			} else {
				v.notes = append(v.notes, both(r.src, final))
			}
		}
	} else {
		v.out = outMoved
		if srcThere {
			if r.verified {
				v.notes = append(v.notes, "The original is still at "+r.src+"; remove it yourself if you don't need it.")
			} else {
				v.notes = append(v.notes, both(r.src, final))
			}
		}
	}
	if r.start {
		if err := m.c.Start(ctx, r.hash); err != nil {
			if isTimeout(err) || ctx.Err() != nil {
				return ask("how to start the torrent", err)
			}
			m.log.Warn("mover: could not start the torrent", "hash", r.hash, "err", err)
			v.why, v.startFailed = "The torrent is stopped: start it from the list.", true
		}
	}
	return v, nil
}

// dropStaging removes a half-made copy. It returns only a timeout or the end
// of ctx; any other failure goes into the verdict as a note.
func (m *Mover) dropStaging(ctx context.Context, staging string, v *verdict) error {
	there, err := m.c.Exists(ctx, staging)
	if err == nil && there {
		err = m.c.RemoveTree(ctx, staging)
	}
	if err == nil {
		return nil
	}
	if isTimeout(err) || ctx.Err() != nil {
		return err
	}
	m.log.Warn("mover: could not remove the half-made copy", "path", staging, "err", err)
	v.stagingLeft = true
	v.notes = append(v.notes, "A half-made copy may still be at "+staging+"; remove it yourself.")
	return nil
}
