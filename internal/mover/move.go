package mover

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt"
)

// errAlreadyThere means the data is already in the folder asked for.
var errAlreadyThere = errors.New("It is already in that folder.")

// spec is what a move needs to know about the torrent.
type spec struct {
	src    string // the data: a file or a folder, as rtorrent reports it
	name   string // its name inside the parent folder
	parent string // the folder it sits in
}

// plan checks a move of t into dest, against the torrents in all. It reads
// nothing from rtorrent.
func (m *Mover) plan(t client.Torrent, dest string, all []client.Torrent) (spec, error) {
	if !t.Complete || t.Hashing {
		return spec{}, fail("Wait until the torrent has finished before moving it.")
	}
	// The same rule as removing data: the path must be named after the
	// torrent, in the folder it was saved in.
	src, err := t.OwnDataPath()
	switch {
	case errors.Is(err, client.ErrNoDataPath):
		return spec{}, fail("rtorrent doesn't say where the files are, so Agos won't move them.")
	case errors.Is(err, client.ErrNotNamed):
		// d.directory.set puts the torrent at <directory>/<d.name>.
		return spec{}, fail("This torrent's folder was renamed, so Agos can't move it safely.")
	case err != nil:
		return spec{}, fail("The files aren't where rtorrent says they are, so Agos won't move them.")
	}
	sp := spec{src: src, name: path.Base(src), parent: path.Dir(src)}
	switch {
	case sp.name == copiedMarker:
		return spec{}, fail("A torrent with the name %s can't be moved.", copiedMarker)
	case dest == sp.parent:
		return spec{}, errAlreadyThere
	case contains(sp.src, dest):
		return spec{}, fail("A torrent can't be moved into its own folder.")
	case client.SharedFolder(sp.src, t.Hash, all):
		return spec{}, fail("%s", sharedMessage)
	}
	return sp, nil
}

// job is one move of one torrent. run does as much as it can and may be called
// again from the top after a timeout: every step it has finished is skipped,
// and a step that may have happened without the reply arriving is checked
// against the disk before it is repeated. The fields after planned record how
// far it got.
//
// Both paths run in the same order: save the crash row, stop and close the
// torrent (rtorrent refuses to change the directory of an open download),
// move the files, point the torrent at them, start it if it was running, and
// only then clear the row.
type job struct {
	m    *Mover
	hash string
	dest string
	auto bool // queued by the mover itself, not asked for by a person

	planned bool
	t       client.Torrent
	sp      spec
	cross   bool
	active  bool // the torrent was running when the move began

	madeDir, checked, devChecked bool
	dirSet, dirTried             bool // d.directory.set was sent / answered
	renameTried, renamed         bool
	rowSaved, statsOK            bool
	stopTried, stopped           bool // a stop was sent / both d.stop and d.close were answered
	stagingReady, copyTried      bool
	copyStarted, copyDone        bool
	srcFiles                     int
	srcBytes                     int64
	lastFiles                    int
	lastBytes                    int64
	idle                         int
	failure                      error
	noRollback                   bool
	restarted, cleaned           bool
	srcGone, stagingGone         bool
	keepRow                      bool   // the row must outlive the job: the next Sweep has work to do
	cleanupFailed, note          string // plain words for the problem text

	// Result.
	moved bool
	from  string
}

func (m *Mover) newJob(hash, dest string) *job { return &job{m: m, hash: hash, dest: dest} }

func (j *job) staging() string  { return path.Join(j.dest, stagingPrefix+j.hash) }
func (j *job) copyRoot() string { return path.Join(j.staging(), j.sp.name) }
func (j *job) marker() string   { return path.Join(j.staging(), copiedMarker) }
func (j *job) final() string    { return path.Join(j.dest, j.sp.name) }

// giveUpBudget bounds the clean-up after the queue gives up on a move.
const giveUpBudget = 2 * time.Minute

// run moves the torrent. It returns nil when the move is done (or there was
// nothing to do), a timeout wrapped for retry when rtorrent stopped
// answering, and otherwise an error whose text is fit to show.
func (j *job) run(ctx context.Context) error {
	m := j.m
	if !j.planned {
		m.refresh(ctx)
		t, ok := m.st.Get(j.hash)
		if !ok {
			return nil // gone before it started: nothing to move, nothing to report
		}
		sp, err := m.plan(t, j.dest, m.st.Snapshot().Torrents)
		if errors.Is(err, errAlreadyThere) {
			return nil
		}
		if err != nil {
			// The mover meets a torrent it refused again at every start and
			// every Enable: say the same reason once, not each time.
			if !j.auto || !m.problemOpen(t.Hash, err.Error()) {
				m.problem(t, err.Error())
			}
			return err
		}
		if m.Moving(j.hash) {
			return ErrMoving
		}
		j.t, j.sp, j.active, j.from, j.planned = t, sp, t.Active, sp.parent, true
		m.setRunning(j.hash, true)
	}
	var err error
	if j.failure != nil {
		err = j.failure
	} else {
		err = j.step(ctx)
	}
	switch {
	case err == nil:
		j.succeeded()
		return nil
	case ctx.Err() != nil:
		return err // shutting down: leave everything as it is for the next start
	case isTimeout(err):
		return j.retry(err)
	}
	if j.failure == nil {
		j.failure = err
		j.m.log.Warn("mover: a move failed", "hash", j.hash, "err", err)
	}
	moved, cerr := j.cleanup(ctx)
	if cerr != nil {
		if ctx.Err() != nil {
			return cerr
		}
		return j.retry(cerr) // cleanup returns only timeouts and the context's end
	}
	if moved { // the files and the torrent are at the destination after all
		j.failure = nil
		j.succeeded()
		return nil
	}
	j.settleRow()
	j.finish()
	reason := sentences(plain(j.failure), j.cleanupFailed)
	if !j.here() { // the torrent is gone from rtorrent: say where its files are
		reason = sentences(reason, "The torrent is no longer in rtorrent", j.dataNote(ctx))
	}
	m.problem(j.t, reason)
	return &userError{reason}
}

// retry hands a timeout to the queue. If the queue gives up, the move first
// reconciles as far as rtorrent lets it, and only then records the problem.
func (j *job) retry(err error) error {
	return &retryErr{err: err, onGiveUp: j.giveUp}
}

// touched reports whether the move has changed anything yet.
func (j *job) touched() bool {
	return j.rowSaved || j.stopTried || j.copyTried || j.renameTried || j.dirTried
}

// here reports whether rtorrent still lists the torrent.
func (j *job) here() bool { _, ok := j.m.st.Get(j.hash); return ok }

// recon is what reconcile needs to know about this job.
func (j *job) recon() recon {
	return recon{hash: j.hash, src: j.sp.src, dest: j.dest, multi: j.t.Multi,
		start: j.active && j.stopTried && !j.restarted, gone: !j.here(),
		verified: j.cross && j.renamed}
}

// giveUp runs when the queue has stopped retrying. It does not guess how far
// the move got: it reads where the files are and where rtorrent points the
// torrent (reconcile) and makes them agree. If that can't be done it changes
// nothing more, leaves the torrent stopped and the row in place, and says so.
// It records the problem or the move, and returns the words for the queue.
func (j *job) giveUp() string {
	base := "rtorrent stopped answering during the move."
	if !j.touched() {
		j.finish()
		reason := base + " Nothing was changed."
		j.m.problem(j.t, reason)
		return reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), giveUpBudget)
	defer cancel()
	v, err := j.m.reconcile(ctx, j.recon())
	if err != nil { // rtorrent still can't be asked
		v.out, v.why = outHeld, "Agos couldn't reach rtorrent to check where the files are, so the torrent was left stopped."
	}
	if v.out != outHeld && j.recon().start {
		j.restarted = !v.startFailed
	}
	reason := base
	switch {
	case !v.done():
		j.keepRow = true
		reason = sentences(reason, v.why, v.text())
	case v.out == outGone:
		reason = sentences(reason, "The torrent is no longer in rtorrent, so nothing more was done", v.text(), j.dataNote(ctx))
		j.settleRow()
		j.finish()
		j.m.problem(j.t, reason)
		return reason
	case v.out == outMoved:
		j.keepRow = v.stagingLeft
		reason = sentences(reason, "The files were moved to "+j.dest+" and the torrent is running from there", v.text())
		j.note = v.text()
		j.succeeded() // records the move (and a problem for any note)
		return reason
	default:
		j.keepRow = v.stagingLeft
		said := ""
		if !v.bothThere {
			said = "Nothing was moved"
			if j.active && j.stopTried {
				said += ", and the torrent was started again"
			}
		}
		reason = sentences(reason, said, v.text())
	}
	j.settleRow()
	j.finish()
	j.m.problem(j.t, reason)
	return reason
}

// dataNote says in plain words where the torrent's files are now, for a move
// that ended with the torrent gone from rtorrent: nothing points at them any
// more, so the person has to know where to look.
func (j *job) dataNote(ctx context.Context) string {
	src, final := j.sp.src, j.final()
	inSrc, err1 := j.m.c.Exists(ctx, src)
	inFinal, err2 := j.m.c.Exists(ctx, final)
	switch {
	case err1 != nil || err2 != nil:
		return "Agos couldn't check where the files are: look in " + src + " and " + final + "."
	case inSrc && inFinal:
		return "The files are at " + src + " and at " + final + ", a copy at each. Check which is complete before removing either."
	case inSrc:
		return "The files are still at " + src + "."
	case inFinal:
		return "The files are at " + final + "."
	}
	return "Agos can't find the files at " + src + " or at " + final + "."
}

// finish lets go of the torrent: no longer marked moving.
func (j *job) finish() {
	if j.planned {
		j.m.setRunning(j.hash, false)
	}
}

// settleRow clears the crash row unless something is left that the next
// Sweep must tidy: a torrent that was not started again, a copy not removed.
func (j *job) settleRow() {
	if !j.keepRow {
		j.clearRow()
	}
}

func (j *job) succeeded() {
	m := j.m
	j.moved = true
	j.settleRow()
	j.finish()
	m.markRecent(j.hash)
	detail := j.dest
	if j.note != "" {
		detail += ". " + j.note
	}
	m.activity("moved", j.t, detail)
	if err := m.db.ResolveProblem(problemKind, j.hash); err != nil {
		m.log.Error("mover: clearing a problem", "hash", j.hash, "err", err)
	}
	if j.note != "" {
		m.problem(j.t, j.note)
	}
}

// plain turns an error into words fit for the interface: never what rtorrent
// or the shell printed.
func plain(err error) string {
	var u *userError
	switch {
	case errors.As(err, &u):
		return u.msg
	case errors.Is(err, rt.ErrExists):
		return "Something with this name is already there"
	}
	return "The move didn't finish."
}

// step does the move. It returns nil only when everything, including
// restarting the torrent, is done.
func (j *job) step(ctx context.Context) error {
	m, c := j.m, j.m.c
	if !j.madeDir {
		parent := path.Dir(j.dest)
		there, err := c.Exists(ctx, parent)
		if err != nil {
			return err
		}
		if !there {
			return fail("The folder %s doesn't exist", parent)
		}
		if err := c.MkdirAll(ctx, j.dest); err != nil {
			return err
		}
		j.madeDir = true
	}
	if !j.devChecked {
		same, err := j.sameFilesystem(ctx)
		if err != nil {
			return err
		}
		j.cross, j.devChecked = !same, true
	}
	if !j.checked {
		there, err := c.Exists(ctx, j.final())
		if err != nil {
			return err
		}
		if there {
			return fail("Something with this name is already there")
		}
		j.checked = true
	}
	// Another torrent may have arrived in this folder since the request.
	if !j.rowSaved && !j.dirSet && !j.renameTried && !j.stopTried && client.SharedFolder(j.sp.src, j.hash, m.st.Snapshot().Torrents) {
		return fail("%s", sharedMessage)
	}
	if !j.rowSaved {
		if err := j.saveRow(); err != nil {
			return err
		}
		j.rowSaved = true
	}
	if !j.stopped {
		// Sent again after a timeout until both calls have been answered: a
		// lost reply may hide a request rtorrent never ran.
		j.stopTried = true
		if err := c.Stop(ctx, j.hash); err != nil { // d.stop, then d.close
			return err
		}
		j.stopped = true
	}
	if j.cross {
		return j.stepCross(ctx)
	}
	return j.stepSame(ctx)
}

// sameFilesystem reports whether a rename from the torrent's folder into dest
// is one rename(2): the same device and the same findmnt target. Equal device
// ids alone are not enough (a bind mount shares its disk's device, and mv
// across it silently copies with rtorrent blocked until it ends). If findmnt
// can't answer, the answer is "no": the move takes the copy path.
func (j *job) sameFilesystem(ctx context.Context) (bool, error) {
	c := j.m.c
	sd, err := c.Device(ctx, j.sp.parent)
	if err != nil {
		return false, err
	}
	dd, err := c.Device(ctx, j.dest)
	if err != nil {
		return false, err
	}
	if sd != dd {
		return false, nil
	}
	sm, err := c.MountTarget(ctx, j.sp.parent)
	if err == nil {
		var dm string
		if dm, err = c.MountTarget(ctx, j.dest); err == nil {
			return sm == dm, nil
		}
	}
	// rt.Client.SameFilesystem passes ErrCantTell on; a move knows the safe
	// answer, which is to copy.
	if errors.Is(err, rt.ErrCantTell) {
		j.m.log.Warn("mover: can't tell the mount targets apart, so the files are copied", "err", err)
		return false, nil
	}
	return false, err
}

// setDirectory points the torrent at dest. If only saving rtorrent's session
// failed the directory did change, so that is not a failure.
func (j *job) setDirectory(ctx context.Context, dir string) error {
	j.dirTried = true // from here the torrent may point at dir whatever the reply says
	err := j.m.c.SetDirectory(ctx, j.hash, dir)
	if errors.Is(err, rt.ErrSessionSave) {
		j.m.log.Warn("mover: rtorrent changed the directory but could not save its session", "hash", j.hash, "err", err)
		return nil
	}
	return err
}

// rename moves src to dst without overwriting. If the reply is an error, it
// looks at the disk: a move that happened anyway counts as done.
func (j *job) rename(ctx context.Context, src, dst string) error {
	c := j.m.c
	if j.renameTried {
		// An earlier attempt may have got through before its reply was lost.
		srcThere, err := c.Exists(ctx, src)
		if err != nil {
			return err
		}
		if !srcThere {
			dstThere, err := c.Exists(ctx, dst)
			if err != nil {
				return err
			}
			if dstThere {
				return nil
			}
		}
	}
	j.renameTried = true
	err := c.RenameNoClobber(ctx, src, dst)
	if err == nil || isTimeout(err) || ctx.Err() != nil {
		return err
	}
	srcThere, e1 := c.Exists(ctx, src)
	dstThere, e2 := c.Exists(ctx, dst)
	switch {
	case e1 != nil || e2 != nil:
		j.noRollback = true // can't tell what happened; leave things alone
		return fail("The move may or may not have happened. Check the folders %s and %s.", path.Dir(src), path.Dir(dst))
	case !srcThere && dstThere:
		return nil
	}
	return err
}

func (j *job) stepSame(ctx context.Context) error {
	if !j.renamed {
		if err := j.rename(ctx, j.sp.src, j.final()); err != nil {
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
	return j.startAgain(ctx)
}

// startAgain starts the torrent after the switch-over if it was running. The
// files are moved by now, so a start that fails is a note, not a failed move;
// the row stays so the next Sweep tries again.
func (j *job) startAgain(ctx context.Context) error {
	if err := j.restart(ctx); err != nil {
		if isTimeout(err) || ctx.Err() != nil {
			return err
		}
		j.m.log.Warn("mover: could not start the torrent again", "hash", j.hash, "err", err)
		j.m.refresh(ctx)
		if j.here() {
			j.note = strings.TrimSpace(j.note + " The files moved, but the torrent couldn't be started again: start it from the list.")
		} else {
			j.note = strings.TrimSpace(j.note + " The torrent is no longer in rtorrent. " + j.dataNote(ctx))
		}
		j.keepRow = true
	}
	return nil
}

// cleanup settles a failed move: the data and the torrent are made to agree
// wherever the data is, and the torrent is started again if it was running.
// It returns moved when the files turn out to be at the destination with the
// torrent pointing there (the failure was a lost reply, not a failed step).
// It returns an error only for a timeout or the context's end; everything
// else goes into cleanupFailed in plain words, and keepRow is set whenever
// the next Sweep has work to do.
func (j *job) cleanup(ctx context.Context) (moved bool, err error) {
	if j.noRollback {
		j.keepRow = true
		j.cleanupFailed = "Agos couldn't tell where the files are, so the torrent was left stopped. Check " + j.sp.parent + " and " + j.dest + "."
		return false, nil
	}
	if !j.touched() {
		return false, nil
	}
	v, err := j.m.reconcile(ctx, j.recon())
	if err != nil {
		return false, err
	}
	if v.out != outHeld && j.recon().start {
		j.restarted = !v.startFailed
	}
	switch {
	case !v.done():
		j.keepRow = true
		j.cleanupFailed = sentences(v.why, v.text())
	case v.out == outMoved:
		j.keepRow = v.stagingLeft
		j.note = v.text()
		return true, nil
	default:
		j.keepRow = v.stagingLeft
		j.cleanupFailed = v.text()
	}
	return false, nil
}

// restart starts the torrent again if the move stopped it and it was running.
func (j *job) restart(ctx context.Context) error {
	if j.stopTried && j.active && !j.restarted {
		if err := j.m.c.Start(ctx, j.hash); err != nil {
			return err
		}
		j.restarted = true
	}
	return nil
}
