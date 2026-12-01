package mover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/state"
)

// Settings keys, in the settings table.
const (
	keyEnabled   = "mover.enabled"
	keyBase      = "mover.base"
	keyOverrides = "mover.overrides"
	// keyRevision counts the changes to the settings above; a save names the
	// revision it was built from (see Update).
	keyRevision = "mover.revision"
	rowPrefix   = "moving:"
	// copiedMarker is written inside the staging folder by the copy command,
	// only if cp exited 0. A torrent can't be named this: plan refuses it.
	copiedMarker = ".agos-copied"
)

const (
	undoWindow     = 10 * time.Minute
	recentlyMoved  = 30 * time.Second
	defaultPoll    = 2 * time.Second
	defaultStall   = 30 // polls with no change before a copy counts as failed
	sharedMessage  = "Other torrents keep files in the same folder, so Agos won't move them."
	problemKind    = "move_failed"
	movingErrorMsg = "This torrent is being moved."
)

var (
	// ErrMoving is returned for a change to a torrent that is being moved.
	ErrMoving = errors.New(movingErrorMsg)
	// ErrNoTorrent means the torrent is not in rtorrent's list.
	ErrNoTorrent = errors.New("That torrent isn't in rtorrent's list.")
	// ErrUnknownUndo means the undo token is wrong, used or older than ten minutes.
	ErrUnknownUndo = errors.New("That change can no longer be undone.")
)

// userError is a failure whose message is fit to show as it is.
type userError struct{ msg string }

func (e *userError) Error() string { return e.msg }

func fail(format string, a ...any) error { return &userError{fmt.Sprintf(format, a...)} }

// RT is what the mover needs from rtorrent; *rt.Client satisfies it.
type RT interface {
	Exists(ctx context.Context, p string) (bool, error)
	Device(ctx context.Context, p string) (string, error)
	MountTarget(ctx context.Context, p string) (string, error)
	Directory(ctx context.Context, hash string) (string, error)
	MkdirAll(ctx context.Context, p string) error
	RenameNoClobber(ctx context.Context, src, dst string) error
	CopyTree(ctx context.Context, src, dst, marker string) error
	RemoveTree(ctx context.Context, p string) error
	TreeStats(ctx context.Context, p string) (files int, bytes int64, err error)
	DiskUsage(ctx context.Context, p string) (total, free int64, err error)
	SetDirectory(ctx context.Context, hash, dir string) error
	SetLabel(ctx context.Context, hash, label string) error
	Start(ctx context.Context, hash string) error
	Stop(ctx context.Context, hash string) error
	DefaultDir(ctx context.Context) (string, error)
	Protect(paths ...string)
	Protected() []string
}

// Option changes how New builds a Mover.
type Option func(*Mover)

// WithClock sets the clock used for undo tokens and activity times.
func WithClock(now func() time.Time) Option { return func(m *Mover) { m.now = now } }

// WithPoll sets how often a copy is looked at, and how many looks without any
// change make it a failed copy.
func WithPoll(every time.Duration, stallPolls int) Option {
	return func(m *Mover) { m.poll, m.stall = every, stallPolls }
}

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option { return func(m *Mover) { m.log = l } }

// Mover moves finished downloads. Every change it makes to rtorrent or to the
// disk runs as an action in the queue, so one thing happens at a time; its
// methods only read the in-memory store and the settings, then enqueue.
//
// A copy across disks is polled inside its queue action. While it runs, the
// queue is occupied and nothing else (starts, stops, adds) happens. That is
// accepted for the first version.
type Mover struct {
	c   RT
	st  *state.Store
	q   *queue.Queue
	db  *db.DB
	now func() time.Time
	log *slog.Logger

	poll  time.Duration
	stall int

	mu         sync.Mutex
	dir        string // rtorrent's download folder, once known
	running    map[string]bool
	queuedAuto map[string]bool
	recent     map[string]time.Time
	undo       map[string]*undoEntry
	noted      map[string]string // recovery problems already recorded, by hash
	// absent counts, for each crash row whose torrent recovery could not
	// find, the lists since then that named other torrents but not it. The
	// row is dropped only at goneAfter: an empty or partial answer from a
	// rtorrent still loading its session must not look like a removal.
	absent map[string]int
	// resweep: the last Sweep saw an empty list, so it runs again after the
	// first list that is not empty.
	resweep bool

	// setMu makes Update's check of the revision and the change it allows one
	// step, so two saves built from the same revision can't both land.
	setMu sync.Mutex
}

// goneAfter is how many lists in a row that name other torrents must miss a
// crash row's torrent before it counts as gone from rtorrent.
const goneAfter = 3

type undoEntry struct {
	hash     string
	oldLabel string
	at       time.Time
	// Filled in by the forward action: where it moved the data from and to.
	moved    bool
	from, to string
}

// New returns a mover. Nothing happens until it is told of finished torrents
// (HandleFinished), asked to Sweep, or given a request.
func New(c RT, st *state.Store, q *queue.Queue, d *db.DB, opts ...Option) *Mover {
	m := &Mover{
		c: c, st: st, q: q, db: d, now: time.Now, log: slog.Default(),
		poll: defaultPoll, stall: defaultStall,
		running: map[string]bool{}, queuedAuto: map[string]bool{},
		recent: map[string]time.Time{}, undo: map[string]*undoEntry{}, noted: map[string]string{},
		absent: map[string]int{},
	}
	for _, o := range opts {
		o(m)
	}
	st.OnPolled(m.handlePoll)
	// Reads only the settings table: the saved folders are protected from the
	// moment the Mover exists, not once a Sweep or Configure happens to run.
	m.protect(m.Settings())
	return m
}

// Settings reads the current settings. The mover is off until Enable.
func (m *Mover) Settings() Settings {
	s := Settings{Overrides: map[string]string{}}
	s.Enabled = m.db.GetDefault(keyEnabled, "0") == "1"
	s.Base = m.db.GetDefault(keyBase, "")
	if raw := m.db.GetDefault(keyOverrides, ""); raw != "" {
		if err := json.Unmarshal([]byte(raw), &s.Overrides); err != nil || s.Overrides == nil {
			s.Overrides = map[string]string{}
		}
	}
	return s
}

// Configure checks and saves the base folder and the per-label overrides. Both
// must be full paths. The folders are protected, so nothing can ever delete one.
// An empty base means none is chosen yet.
func (m *Mover) Configure(base string, overrides map[string]string) error {
	ns, err := Normalize(base, overrides)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(ns.Overrides)
	if err != nil {
		return err
	}
	if err := m.db.Set(keyBase, ns.Base); err != nil {
		return err
	}
	if err := m.db.Set(keyOverrides, string(raw)); err != nil {
		return err
	}
	m.protect(ns)
	return nil
}

// protect tells the client never to delete the mover's destination folders.
func (m *Mover) protect(s Settings) {
	var ps []string
	if s.Base != "" {
		ps = append(ps, s.Base)
	}
	for _, d := range s.Overrides {
		ps = append(ps, d)
	}
	if len(ps) > 0 {
		m.c.Protect(ps...)
	}
}

// Enable switches the mover on and starts a sweep, so what is already waiting
// moves. The caller shows Preview first and asks the user to confirm.
func (m *Mover) Enable() error {
	if err := m.db.Set(keyEnabled, "1"); err != nil {
		return err
	}
	m.Sweep()
	return nil
}

// Disable switches the mover off. Moves already queued check the setting
// again and stand down.
func (m *Mover) Disable() error { return m.db.Set(keyEnabled, "0") }

// ErrStale means a save was built from settings that have changed since.
var ErrStale = errors.New("The mover's settings were changed after this page loaded them.")

// Revision names the saved settings as they are now. It changes with every
// save that Update lets through.
func (m *Mover) Revision() int64 {
	var n int64
	fmt.Sscan(m.db.GetDefault(keyRevision, "0"), &n)
	return n
}

// Update runs change only if the settings are still at revision rev, and
// then moves the revision on; otherwise it returns ErrStale and changes
// nothing. A save that hung and lands late can't undo one made since.
func (m *Mover) Update(rev int64, change func() error) error {
	m.setMu.Lock()
	defer m.setMu.Unlock()
	if rev != m.Revision() {
		return ErrStale
	}
	err := change()
	// Moved on even after a failed change: part of it may have been saved.
	if serr := m.db.Set(keyRevision, fmt.Sprint(m.Revision()+1)); err == nil {
		err = serr
	}
	return err
}

// Ready reports whether the download folder is known, which Preview needs.
func (m *Mover) Ready() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dir != ""
}

// DownloadDir is rtorrent's download folder, or "" until it is known.
func (m *Mover) DownloadDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dir
}

// Preview counts the torrents switching the mover on would move now, and
// their size. It reads the store only. Before the download folder is known it
// says 0, 0; Ready tells that case apart.
func (m *Mover) Preview() (count int, bytes int64) {
	s := m.Settings()
	count, bytes, _ = m.PreviewWith(s)
	return count, bytes
}

// PreviewWith is Preview for settings not yet saved.
func (m *Mover) PreviewWith(s Settings) (count int, bytes int64, ready bool) {
	m.mu.Lock()
	dir := m.dir
	m.mu.Unlock()
	if dir == "" {
		return 0, 0, false
	}
	s.Enabled = true
	for _, t := range m.st.Snapshot().Torrents {
		if Eligible(t, dir, s) {
			count++
			bytes += t.Size
		}
	}
	return count, bytes, true
}

// Moving reports whether the torrent's data is being moved right now.
func (m *Mover) Moving(hash string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running[hash]
}

func (m *Mover) setRunning(hash string, on bool) {
	m.mu.Lock()
	if on {
		m.running[hash] = true
	} else {
		delete(m.running, hash)
	}
	m.mu.Unlock()
	m.st.SetMoving(hash, on)
}

// refresh reads rtorrent's list into the store now. A move changes where a
// torrent is, and the next step (an undo queued right behind it, say) must see
// that, not the picture from up to a poll ago.
func (m *Mover) refresh(ctx context.Context) { m.st.Poll(ctx) }

// ensureDir learns rtorrent's download folder.
func (m *Mover) ensureDir(ctx context.Context) (string, error) {
	m.mu.Lock()
	dir := m.dir
	m.mu.Unlock()
	if dir != "" {
		return dir, nil
	}
	d, err := m.c.DefaultDir(ctx)
	if err != nil {
		return "", err
	}
	clean, ok := cleanAbs(d)
	if !ok {
		return "", fail("rtorrent's download folder isn't a full path.")
	}
	m.mu.Lock()
	m.dir = clean
	m.mu.Unlock()
	return clean, nil
}

// retryErr marks an error the queue will retry. If the queue gives up it calls
// GiveUpMessage, which is where the move lets go of what it was holding.
type retryErr struct {
	err      error
	onGiveUp func() string
}

func (e *retryErr) Error() string         { return e.err.Error() }
func (e *retryErr) Unwrap() error         { return e.err }
func (e *retryErr) GiveUpMessage() string { return e.onGiveUp() }

func isTimeout(err error) bool { return errors.Is(err, scgi.ErrTimeout) }

func (m *Mover) activity(kind string, t client.Torrent, detail string) {
	if _, err := m.db.AddActivity(db.Activity{At: m.now().Unix(), Kind: kind, Hash: t.Hash, Name: t.Name, Detail: detail}); err != nil {
		m.log.Error("mover: writing activity", "kind", kind, "hash", t.Hash, "err", err)
	}
}

func (m *Mover) problem(t client.Torrent, reason string) {
	err := m.db.UpsertProblem(db.Problem{Kind: problemKind, Hash: t.Hash, Name: t.Name, Reason: reason, Since: m.now().Unix()})
	if err != nil {
		m.log.Error("mover: saving a problem", "hash", t.Hash, "err", err)
	}
	m.activity("move_failed", t, reason)
}

func (m *Mover) markRecent(hash string) {
	m.mu.Lock()
	m.recent[hash] = m.now()
	m.mu.Unlock()
}

func (m *Mover) wasRecent(hash string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.recent[hash]
	if ok && m.now().Sub(at) > recentlyMoved {
		delete(m.recent, hash)
		return false
	}
	return ok
}

// HandleFinished moves a torrent that has just finished, if the mover is on.
// Register it with Store.OnFinished; it only enqueues.
func (m *Mover) HandleFinished(t client.Torrent) {
	if !t.Complete || !m.Settings().Enabled {
		return
	}
	m.enqueueAuto(t)
}

// enqueueAuto queues a move of one torrent, unless one is already queued.
func (m *Mover) enqueueAuto(t client.Torrent) {
	m.mu.Lock()
	if m.queuedAuto[t.Hash] {
		m.mu.Unlock()
		return
	}
	m.queuedAuto[t.Hash] = true
	m.mu.Unlock()
	release := func() {
		m.mu.Lock()
		delete(m.queuedAuto, t.Hash)
		m.mu.Unlock()
	}
	var j *job
	m.q.Enqueue(queue.Action{Kind: "move", Hash: t.Hash, Label: "Move " + t.Name, Do: func(ctx context.Context) error {
		if j == nil {
			dir, err := m.ensureDir(ctx)
			if err != nil {
				return m.settle(ctx, err, release)
			}
			cur, ok := m.st.Get(t.Hash)
			s := m.Settings()
			if !ok || m.wasRecent(t.Hash) || !Eligible(cur, dir, s) {
				release()
				return nil
			}
			dest, _, _ := Destination(cur.Label, s)
			j = m.newJob(t.Hash, dest)
			j.auto = true
		}
		err := j.run(ctx)
		return m.settle(ctx, err, release)
	}})
}

// settle passes an action's error on to the queue, making sure a timeout that
// is given up on also lets go of the action's bookkeeping. release runs when
// the action ends for good.
func (m *Mover) settle(ctx context.Context, err error, release func()) error {
	var re *retryErr
	switch {
	case err == nil, ctx.Err() != nil:
		release()
		return err
	case errors.As(err, &re):
		inner := re.onGiveUp
		re.onGiveUp = func() string { msg := inner(); release(); return msg }
		return err
	case isTimeout(err):
		return &retryErr{err: err, onGiveUp: func() string {
			release()
			return "rtorrent didn't answer."
		}}
	}
	release()
	return err
}

// Sweep runs at start-up, after the first good poll. It first undoes what a
// move that was cut short left behind, then queues every torrent the mover
// should move. It only enqueues.
func (m *Mover) Sweep() {
	m.q.Enqueue(queue.Action{Kind: "sweep", Label: "Tidy up and move finished downloads", Do: func(ctx context.Context) error {
		dir, err := m.ensureDir(ctx)
		if err != nil {
			return m.settle(ctx, err, func() {})
		}
		if err := m.recoverRows(ctx); err != nil {
			return m.settle(ctx, err, func() {})
		}
		s := m.Settings()
		m.protect(s)
		snap := m.st.Snapshot()
		if len(snap.Torrents) == 0 {
			// rtorrent may still be loading its session: look again once it
			// lists something, so what finished meanwhile still moves.
			m.mu.Lock()
			m.resweep = true
			m.mu.Unlock()
		}
		if !s.Enabled {
			return nil
		}
		for _, t := range snap.Torrents {
			if Eligible(t, dir, s) {
				m.enqueueAuto(t)
			}
		}
		return nil
	}})
}

// handlePoll hears every list the store applies. A crash row recovery is
// waiting on is settled by another Sweep as soon as its torrent is listed, or
// once goneAfter lists that name other torrents have all missed it. An empty
// list counts for nothing.
func (m *Mover) handlePoll(n int, has func(string) bool) {
	if n == 0 {
		return
	}
	m.mu.Lock()
	sweep := m.resweep
	m.resweep = false
	for h, c := range m.absent {
		switch {
		case has(h):
			delete(m.absent, h)
			sweep = true
		case c < goneAfter:
			m.absent[h] = c + 1
			sweep = sweep || c+1 == goneAfter
		}
	}
	m.mu.Unlock()
	if sweep {
		m.Sweep()
	}
}

// waitForGone reports whether a crash row whose torrent is not listed now has
// been missed by goneAfter lists in a row; until then it starts or keeps the
// count, and the row is kept.
func (m *Mover) waitForGone(hash string) (gone bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.absent[hash]
	if !ok {
		m.absent[hash] = 0
	}
	return c >= goneAfter
}

// moveRow is what a cross-disk move saves before it stops the torrent.
type moveRow struct {
	Active bool   `json:"active"`
	Src    string `json:"src"`
	Dest   string `json:"dest"`
}

// problemOnce records a problem for a row that recovery could not finish, once
// per reason: every Sweep meets the same row again, and saying the same thing
// each time would bury the activity list.
func (m *Mover) problemOnce(t client.Torrent, reason string) {
	m.mu.Lock()
	same := m.noted[t.Hash] == reason
	m.noted[t.Hash] = reason
	m.mu.Unlock()
	if !same {
		m.problem(t, reason)
	}
}

// problemOpen reports whether the torrent's open move problem already gives
// this reason. It reads the database, so it holds across restarts. A failed
// read counts as no: saying a thing twice beats not saying it.
func (m *Mover) problemOpen(hash, reason string) bool {
	ps, err := m.db.OpenProblems()
	if err != nil {
		m.log.Error("mover: reading problems", "err", err)
		return false
	}
	for _, p := range ps {
		if p.Kind == problemKind && p.Hash == hash && p.Reason == reason {
			return true
		}
	}
	return false
}

// forget drops the memory of a recovery problem once its row is gone.
func (m *Mover) forget(hash string) {
	m.mu.Lock()
	delete(m.noted, hash)
	delete(m.absent, hash)
	m.mu.Unlock()
}

// rowName is the name to show for a row whose torrent rtorrent no longer has.
func rowName(hash, src string, srcOK bool) string {
	if srcOK {
		return path.Base(src)
	}
	return hash
}

// goneNote says where the files of a row whose torrent is gone may be: nothing
// points at them any more.
func goneNote(src string, srcOK bool, dest string) string {
	if !srcOK {
		return "Its files may be in " + dest + "."
	}
	return "Its files may be at " + src + " or at " + path.Join(dest, path.Base(src)) + "."
}

// recoverRows settles moves that were cut short (a crash, a restart). For each
// row it reads the facts (reconcile): where the files are and where rtorrent
// points the torrent, makes them agree, and starts the torrent if it was
// running. A row is cleared only once that is done. If it can't be done (the
// facts can't be read, or contradict each other) the row stays, the torrent is
// left as it is, and a problem is recorded once.
func (m *Mover) recoverRows(ctx context.Context) error {
	rows, err := m.db.ListSettings(rowPrefix)
	if err != nil {
		return err
	}
	started := false
	defer func() {
		if started {
			m.refresh(ctx) // so the sweep sees the torrent running again
		}
	}()
	for key, raw := range rows {
		hash := strings.TrimPrefix(key, rowPrefix)
		var row moveRow
		_ = json.Unmarshal([]byte(raw), &row)
		src, srcOK := cleanAbs(row.Src)
		dest, destOK := cleanAbs(row.Dest)
		if !destOK || hash == "" || strings.ContainsAny(hash, "/\x00") {
			if err := m.db.DeleteSetting(key); err != nil { // not a row of ours
				return err
			}
			continue
		}
		t, here := m.st.Get(hash)
		if !here && !m.waitForGone(hash) {
			continue // not listed yet: kept, and tried again as the lists come in
		}
		if !here || !srcOK {
			// Nobody to point anywhere: only the half-made copy is cleared.
			var v verdict
			if err := m.dropStaging(ctx, path.Join(dest, stagingPrefix+hash), &v); err != nil {
				return err
			}
			if v.stagingLeft { // keep the row so the next Sweep tries again
				m.problemOnce(client.Torrent{Hash: hash, Name: rowName(hash, src, srcOK)}, sentences("A move that was cut short can't be finished because the torrent is no longer in rtorrent", v.text()))
				continue
			}
			if err := m.db.DeleteSetting(key); err != nil {
				return err
			}
			m.forget(hash)
			if !here {
				m.activity("move_failed", client.Torrent{Hash: hash, Name: rowName(hash, src, srcOK)}, sentences(
					"A move that was cut short was given up because the torrent is no longer in rtorrent",
					goneNote(src, srcOK, dest)))
			}
			continue
		}
		v, err := m.reconcile(ctx, recon{hash: hash, src: src, dest: dest, multi: t.Multi, start: row.Active || t.Active})
		if err != nil {
			return err
		}
		if v.out != outHeld && (row.Active || t.Active) && !v.startFailed {
			started = true
		}
		if !v.done() {
			m.problemOnce(t, sentences("A move that was cut short isn't finished", v.why, v.text()))
			continue
		}
		// Settled. The outcome is recorded now; a leftover folder that could
		// not be removed is reported as only that.
		if v.out == outMoved {
			m.activity("moved", t, dest)
		}
		if err := m.db.DeleteSetting(key); err != nil {
			return err
		}
		m.forget(hash)
		if v.text() != "" {
			m.problem(t, v.text())
		} else if err := m.db.ResolveProblem(problemKind, hash); err != nil {
			m.log.Error("mover: clearing a problem", "hash", hash, "err", err)
		}
	}
	return nil
}
