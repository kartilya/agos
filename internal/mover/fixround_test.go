package mover

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
)

// seq lists the rtorrent methods received, in order, that change a torrent.
func (r *rig) seq() []string {
	var out []string
	for _, c := range r.fake.Calls() {
		switch c {
		case "d.stop", "d.close", "d.directory.set", "d.start":
			out = append(out, c)
		}
	}
	return out
}

// before reports whether every a came before every b in calls.
func before(calls []string, a, b string) bool {
	last, first := -1, len(calls)
	for i, c := range calls {
		if c == a {
			last = i
		}
		if c == b && i < first {
			first = i
		}
	}
	return last >= 0 && first < len(calls) && last < first
}

// A running torrent is stopped and closed before it is pointed anywhere, and
// started afterwards, whichever way its files travel (finding 1, ruling A).
func TestBothPathsStopAndCloseBeforeSettingTheDirectory(t *testing.T) {
	for _, tc := range []struct{ name, dest, dir string }{
		{"same disk", "/media/TV", "/media/TV"},
		{"cross disk", "/vault/TV", "/vault/TV"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.fake.FS.MkdirAll(tc.dest)
			r.enable(strings.TrimSuffix(tc.dest, "/TV"), nil)
			r.add("H1", "a.mkv", "TV", dl, false)
			r.finished("H1")

			got := r.tor("H1")
			if got.Directory != tc.dir || !got.Active || !got.Open {
				t.Fatalf("after: dir %q active %v open %v; problems %+v", got.Directory, got.Active, got.Open, r.problems())
			}
			s := r.seq()
			if !before(s, "d.stop", "d.directory.set") || !before(s, "d.close", "d.directory.set") || !before(s, "d.directory.set", "d.start") {
				t.Errorf("order = %v, want stop and close, then the directory, then start", s)
			}
			if r.calls("d.check_hash") != 0 {
				t.Error("a hash check was sent")
			}
			if _, ok, _ := r.db.Get("moving:H1"); ok {
				t.Error("row left behind")
			}
		})
	}
}

func TestASameDiskMoveLeavesAStoppedTorrentStopped(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false; x.Open = true })
	r.finished("H1")
	got := r.tor("H1")
	if got.Active || got.Directory != "/media/TV" || r.calls("d.start") != 0 {
		t.Fatalf("%+v starts %d problems %+v", got, r.calls("d.start"), r.problems())
	}
}

// The row that lets a restart undo the stop covers the same-disk path too.
func TestTheSameDiskPathKeepsACrashRowWhileItRuns(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	seen := make(chan string, 1)
	r.fake.FS.SetMvHook(func(fs *fake.FS, src, dst string) bool {
		row, _, _ := r.db.Get("moving:H1")
		select {
		case seen <- row:
		default:
		}
		return false
	})
	r.finished("H1")
	var row string
	select {
	case row = <-seen:
	default:
		t.Fatalf("the rename never ran: problems %+v", r.problems())
	}
	if !strings.Contains(row, `"active":true`) || !strings.Contains(row, "/media/TV") || !strings.Contains(row, dl+"/a.mkv") {
		t.Errorf("row during the move = %q", row)
	}
}

// d.directory.set is refused on a same-disk move. The files are in dest and
// the torrent still points at the old place: they disagree, and Agos cannot
// make them agree, so it moves nothing back, leaves the torrent stopped, keeps
// the row and says so. (It used to rename the files back; rtorrent might have
// applied the change, and only the facts can say.)
func TestASameDiskSetDirectoryFailureLeavesEverythingAndKeepsTheRow(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.Fail("d.directory.set", "refused")
	r.finished("H1")
	got := r.tor("H1")
	if !r.fake.FS.Exists("/media/TV/a.mkv") || r.fake.FS.Exists(dl+"/a.mkv") {
		t.Fatalf("the files were moved back: %v %v", r.fake.FS.List(dl), r.fake.FS.List("/media/TV"))
	}
	if got.Active {
		t.Error("the torrent was started although it points at an empty folder")
	}
	p := r.problems()
	if _, ok, _ := r.db.Get("moving:H1"); !ok || len(p) != 1 || !saysStopped(p[0].Reason) {
		t.Errorf("row kept %v, problems %+v", ok, p)
	}
}

// Finding 5: a stop whose request never reached rtorrent must be sent again.
func TestAStopLostBeforeItRanIsSentAgain(t *testing.T) {
	for _, tc := range []struct{ name, base string }{{"same disk", "/media"}, {"cross disk", "/vault"}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOpt{clock: fastClock{}, timeout: 150 * time.Millisecond})
			r.fake.FS.MkdirAll(tc.base + "/TV")
			r.enable(tc.base, nil)
			r.add("H1", "a.mkv", "TV", dl, false)
			r.fake.DropBefore("d.stop", 1)
			var runningAtCopy []bool
			var mu sync.Mutex
			note := func() {
				mu.Lock()
				defer mu.Unlock()
				runningAtCopy = append(runningAtCopy, r.tor("H1").Active)
			}
			r.fake.FS.SetCopyHook(func(src, dst string) error { note(); return nil })
			r.fake.FS.SetMvHook(func(fs *fake.FS, src, dst string) bool { note(); return false })
			r.finished("H1")

			mu.Lock()
			defer mu.Unlock()
			if len(runningAtCopy) == 0 {
				t.Fatalf("nothing moved: problems %+v", r.problems())
			}
			if runningAtCopy[0] {
				t.Error("files were copied or renamed while the torrent was still running")
			}
			if got := r.tor("H1"); got.Directory != tc.base+"/TV" || !got.Active || len(r.problems()) != 0 {
				t.Errorf("after: %+v problems %+v", got, r.problems())
			}
		})
	}
}

// Finding 2, ruling B: equal device ids are not enough; a bind mount has the
// same device and a different mount point, and mv there would copy.
func TestSameDeviceOnAnotherMountPointTakesTheCopyPath(t *testing.T) {
	r := newRig(t)
	r.fake.FS.Mount("/bind", 1) // device 1, like the root, but its own mount point
	r.fake.FS.MkdirAll("/bind/TV")
	r.fake.FS.SetDisk("/bind", 1_000_000, 900_000)
	r.enable("/bind", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.finished("H1")

	if !r.fake.FS.Exists("/bind/TV/a.mkv") || r.fake.FS.Exists(dl+"/a.mkv") || len(r.problems()) != 0 {
		t.Fatalf("not moved: %v problems %+v", r.fake.FS.List("/bind/TV"), r.problems())
	}
	for _, c := range r.fake.CallLog() {
		if len(c.Args) > 1 && c.Args[1] == "mv" && strings.HasPrefix(c.Args[len(c.Args)-2].(string), dl) {
			t.Errorf("mv was run on the original across mount points: %v", c.Args)
		}
	}
	if r.calls("execute.throw.bg") != 1 {
		t.Error("the copy path was not used")
	}
	if got := r.tor("H1"); got.Directory != "/bind/TV" || !got.Active {
		t.Errorf("%+v", got)
	}
}

// hiccup lets a test make chosen calls time out.
type hiccup struct {
	RT
	mu        sync.Mutex
	treeStats func(p string) error
	rename    func(src, dst string) error
	removeFn  func(p string) error
	start     func() error
}

func (h *hiccup) TreeStats(ctx context.Context, p string) (int, int64, error) {
	h.mu.Lock()
	f := h.treeStats
	h.mu.Unlock()
	if f != nil {
		if err := f(p); err != nil {
			return 0, 0, err
		}
	}
	return h.RT.TreeStats(ctx, p)
}
func (h *hiccup) RenameNoClobber(ctx context.Context, a, b string) error {
	if h.rename != nil {
		if err := h.rename(a, b); err != nil {
			return err
		}
	}
	return h.RT.RenameNoClobber(ctx, a, b)
}
func (h *hiccup) RemoveTree(ctx context.Context, p string) error {
	if h.removeFn != nil {
		if err := h.removeFn(p); err != nil {
			return err
		}
	}
	return h.RT.RemoveTree(ctx, p)
}
func (h *hiccup) Start(ctx context.Context, hash string) error {
	if h.start != nil {
		if err := h.start(); err != nil {
			return err
		}
	}
	return h.RT.Start(ctx, hash)
}

// queueClock is a clock the test moves by hand; waits are instant.
type queueClock struct{ testClock }

func (c *queueClock) After(time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	ch <- c.Now()
	return ch
}

// Finding 3, ruling C: a poll that times out after the copy has run for more
// than the queue's ten minutes is one round with no progress, not the end.
func TestAPollTimeoutDuringALongCopyDoesNotEndTheMove(t *testing.T) {
	qc := &queueClock{}
	qc.t = time.Unix(1_700_000_000, 0)
	h := &hiccup{}
	r := newRig(t, rigOpt{clock: qc, wrap: func(c RT) RT { h.RT = c; return h }})
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "Show", "TV", dl, true)
	var once sync.Once
	r.fake.FS.SetCopyHook(func(src, dst string) error {
		qc.Advance(11 * time.Minute) // the copy has been running a long time
		return nil
	})
	var misses int
	h.treeStats = func(p string) error {
		if strings.Contains(p, ".agos-moving-") {
			once.Do(func() { misses++ })
			if misses == 1 && qc.Now().Sub(time.Unix(1_700_000_000, 0)) >= 10*time.Minute {
				misses++
				return scgi.ErrTimeout
			}
		}
		return nil
	}
	r.finished("H1")
	if misses < 2 {
		t.Fatal("the test never made a poll time out after ten minutes")
	}
	if len(r.activity("moved")) != 1 || len(r.problems()) != 0 || !r.fake.FS.Exists("/vault/TV/Show/ep1.mkv") {
		t.Fatalf("the move did not finish: problems %+v", r.problems())
	}
	if got := r.tor("H1"); !got.Active || got.Directory != "/vault/TV/Show" {
		t.Errorf("%+v", got)
	}
}

// When the queue gives up before the switch-over the move cleans up first:
// the staging folder goes, the torrent starts again, and only then is the
// problem recorded.
func TestGivingUpBeforeTheSwitchOverCleansUp(t *testing.T) {
	qc := &queueClock{}
	qc.t = time.Unix(1_700_000_000, 0)
	h := &hiccup{}
	r := newRig(t, rigOpt{clock: qc, wrap: func(c RT) RT { h.RT = c; return h }})
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetCopyHook(func(src, dst string) error { qc.Advance(11 * time.Minute); return nil })
	h.rename = func(src, dst string) error { return scgi.ErrTimeout } // rtorrent stops answering for the rename
	r.finished("H1")

	got := r.tor("H1")
	if !got.Active {
		t.Error("the torrent was left stopped")
	}
	if r.fake.FS.Exists("/vault/TV/.agos-moving-H1") {
		t.Error("the half-made copy was left behind")
	}
	if !r.fake.FS.Exists(dl+"/a.mkv") || got.Directory != dl {
		t.Errorf("the original must stay where it was: dir %q", got.Directory)
	}
	if _, ok, _ := r.db.Get("moving:H1"); ok {
		t.Error("row left behind after a clean-up that worked")
	}
	p := r.problems()
	if len(p) != 1 || saysStopped(p[0].Reason) {
		t.Errorf("problems = %+v", p)
	}
	if r.m.Moving("H1") {
		t.Error("still marked moving")
	}
}

// If rtorrent cannot be reached to start the torrent again, the row stays so
// the next Sweep finishes the job, and the problem says so.
func TestGivingUpWithRtorrentUnreachableKeepsTheRow(t *testing.T) {
	qc := &queueClock{}
	qc.t = time.Unix(1_700_000_000, 0)
	h := &hiccup{}
	r := newRig(t, rigOpt{clock: qc, wrap: func(c RT) RT { h.RT = c; return h }})
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetCopyHook(func(src, dst string) error { qc.Advance(11 * time.Minute); return nil })
	h.rename = func(src, dst string) error { return scgi.ErrTimeout }
	h.start = func() error { return scgi.ErrTimeout }
	r.finished("H1")

	if _, ok, _ := r.db.Get("moving:H1"); !ok {
		t.Error("the row was cleared although the torrent was not restarted")
	}
	p := r.problems()
	if len(p) != 1 || !saysStopped(p[0].Reason) {
		t.Fatalf("problems = %+v", p)
	}
	// The next Sweep finishes it.
	h.start = nil
	h.rename = nil
	r.m.Sweep()
	r.idle()
	if rows, _ := r.db.ListSettings("moving:"); len(rows) != 0 {
		t.Errorf("rows left after the sweep: %v", rows)
	}
}

// Finding 4, ruling D: a clean-up step that fails is reported, and the
// torrent is started anyway.
func TestAFailedCleanupStillRestartsTheTorrentAndSaysWhatIsLeft(t *testing.T) {
	h := &hiccup{}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { h.RT = c; return h }})
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetCopyHook(func(src, dst string) error { return errors.New("disk full") })
	h.removeFn = func(p string) error {
		if strings.Contains(p, ".agos-moving-") {
			return errors.New("fault: rm failed")
		}
		return nil
	}
	r.finished("H1")

	if got := r.tor("H1"); !got.Active {
		t.Error("the torrent was left stopped")
	}
	if _, ok, _ := r.db.Get("moving:H1"); !ok {
		t.Error("the row was cleared although a half-made copy is left")
	}
	p := r.problems()
	if len(p) != 1 || !strings.Contains(p[0].Reason, "/vault/TV") {
		t.Fatalf("problems = %+v: the text must say what is left where", p)
	}
}

func TestAClearUpThatCannotStartTheTorrentSaysItIsStopped(t *testing.T) {
	h := &hiccup{}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { h.RT = c; return h }})
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetCopyHook(func(src, dst string) error { return errors.New("disk full") })
	h.start = func() error { return errors.New("fault: cannot start") }
	r.finished("H1")

	if _, ok, _ := r.db.Get("moving:H1"); !ok {
		t.Error("the row was cleared although the torrent was not restarted")
	}
	p := r.problems()
	if len(p) != 1 || !saysStopped(p[0].Reason) {
		t.Fatalf("problems = %+v", p)
	}
}

// Minor E: a row left for another destination does not stand in for this move.
func TestTheRowDescribesTheMoveThatIsRunning(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.db.Set("moving:H1", `{"active":true,"src":"/data/dl/a.mkv","dest":"/vault/Old"}`)
	seen := make(chan string, 1)
	r.fake.FS.SetCopyHook(func(src, dst string) error {
		row, _, _ := r.db.Get("moving:H1")
		seen <- row
		return nil
	})
	r.finished("H1")
	var row string
	select {
	case row = <-seen:
	default:
		t.Fatalf("the copy never ran: problems %+v", r.problems())
	}
	if !strings.Contains(row, "/vault/TV") || strings.Contains(row, "/vault/Old") {
		t.Errorf("row during the move = %q", row)
	}
}

// Minor F: the saved folders are protected from the moment the Mover exists.
func TestNewProtectsTheSavedFolders(t *testing.T) {
	r := newRig(t)
	r.db.Set(keyBase, "/vault/Library")
	r.db.Set(keyOverrides, `{"TV":"/vault/Shows"}`)
	New(r.rtc, r.st, r.q, r.db)
	p := r.client.Protected()
	if !slices.Contains(p, "/vault/Library") || !slices.Contains(p, "/vault/Shows") {
		t.Errorf("protected = %v", p)
	}
}

// Minor G: a copy that exited non-zero is not accepted because it looks whole.
func TestACopyThatExitedNonZeroIsNotAcceptedEvenIfItLooksWhole(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "Show", "TV", dl, true)
	r.fake.FS.SetCopyExitsNonZero(true)
	r.finished("H1")
	assertSourceIntactAndRunning(t, r, dl+"/Show/sub/ep2.mkv", dl+"/Show")
	if r.fake.FS.Exists("/vault/TV/.agos-moving-H1") {
		t.Error("staging left behind")
	}
}

// A same-disk crash: the files were renamed but the torrent still points at
// the old place. The next Sweep reads where the files are and points the
// torrent at them (the move finishes), then starts it.
func TestSweepRecoversASameDiskMoveCutAfterTheRename(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false })
	r.fake.FS.Rename(dl+"/a.mkv", "/media/TV/a.mkv")
	r.db.Set("moving:H1", `{"active":true,"src":"/data/dl/a.mkv","dest":"/media/TV"}`)
	r.m.Sweep()
	r.idle()
	got := r.tor("H1")
	if !r.fake.FS.Exists("/media/TV/a.mkv") || got.Directory != "/media/TV" || !got.Active {
		t.Errorf("the move was not finished: dir %q active %v %v", got.Directory, got.Active, r.fake.FS.List(dl))
	}
	if rows, _ := r.db.ListSettings("moving:"); len(rows) != 0 {
		t.Errorf("rows left: %v", rows)
	}
}

var _ = client.StatusMoving
