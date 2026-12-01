package mover

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
)

// lost wraps the client for fix round 2: it lets a call really happen and then
// loses its reply, and it can fail the calls the clean-up depends on.
type lost struct {
	RT
	mu          sync.Mutex
	stopHook    func()                // after a real Stop
	renameAfter func(src, dst string) // after a real rename; its reply is lost
	setDirAfter bool                  // the next SetDirectory happens, its reply is lost
	setDirErr   func() error          // SetDirectory fails with this before running
	directory   func() error          // Directory fails with this
	startErr    func() error          // Start fails with this
	log         []string              // Exists (marker, root) and TreeStats calls under staging
}

func (l *lost) Stop(ctx context.Context, h string) error {
	err := l.RT.Stop(ctx, h)
	if err == nil && l.stopHook != nil {
		l.stopHook()
	}
	return err
}
func (l *lost) RenameNoClobber(ctx context.Context, a, b string) error {
	err := l.RT.RenameNoClobber(ctx, a, b)
	if err == nil && l.renameAfter != nil {
		l.renameAfter(a, b)
		return scgi.ErrTimeout
	}
	return err
}
func (l *lost) SetDirectory(ctx context.Context, h, d string) error {
	l.mu.Lock()
	lostReply, errFn := l.setDirAfter, l.setDirErr
	l.mu.Unlock()
	if errFn != nil {
		if err := errFn(); err != nil {
			return err
		}
	}
	err := l.RT.SetDirectory(ctx, h, d)
	if err == nil && lostReply {
		l.mu.Lock()
		l.setDirAfter = false
		l.mu.Unlock()
		return scgi.ErrTimeout
	}
	return err
}
func (l *lost) Directory(ctx context.Context, h string) (string, error) {
	if l.directory != nil {
		if err := l.directory(); err != nil {
			return "", err
		}
	}
	return l.RT.Directory(ctx, h)
}
func (l *lost) Start(ctx context.Context, h string) error {
	if l.startErr != nil {
		if err := l.startErr(); err != nil {
			return err
		}
	}
	return l.RT.Start(ctx, h)
}
func (l *lost) Exists(ctx context.Context, p string) (bool, error) {
	if strings.HasSuffix(p, "/"+copiedMarker) {
		l.mu.Lock()
		l.log = append(l.log, "marker")
		l.mu.Unlock()
	}
	return l.RT.Exists(ctx, p)
}
func (l *lost) TreeStats(ctx context.Context, p string) (int, int64, error) {
	if strings.Contains(p, ".agos-moving-") {
		l.mu.Lock()
		l.log = append(l.log, "stats")
		l.mu.Unlock()
	}
	return l.RT.TreeStats(ctx, p)
}

// giveUpRig is a rig whose queue gives up at the first timeout: the clock is
// moved 11 minutes once the torrent is stopped.
func giveUpRig(t *testing.T) (*rig, *queueClock, *lost) {
	qc := &queueClock{}
	qc.t = time.Unix(1_700_000_000, 0)
	l := &lost{}
	r := newRig(t, rigOpt{clock: qc, wrap: func(c RT) RT { l.RT = c; return l }})
	l.stopHook = func() { qc.Advance(11 * time.Minute) }
	return r, qc, l
}

func assertMovedAndRunning(t *testing.T, r *rig, final, dir string) {
	t.Helper()
	got := r.tor("H1")
	if !r.fake.FS.Exists(final) || got.Directory != dir || !got.Active || !got.Open {
		t.Errorf("want the data at %s and the torrent running there: dir %q active %v open %v", final, got.Directory, got.Active, got.Open)
	}
	if _, ok, _ := r.db.Get("moving:H1"); ok {
		t.Error("row left behind")
	}
	if len(r.activity("moved")) != 1 {
		t.Errorf("moved activity = %+v", r.activity("moved"))
	}
}

func noNothingMovedClaim(t *testing.T, r *rig) {
	t.Helper()
	for _, p := range r.problems() {
		if strings.Contains(p.Reason, "Nothing was moved") {
			t.Errorf("a problem says nothing was moved although the files moved: %q", p.Reason)
		}
	}
}

// Item 1a. The mv ran but its reply was lost, then the queue gave up. The
// files are in dest and the torrent still points at src: give-up must see
// that and finish the move, not start the torrent at an empty folder.
func TestGiveUpAfterALostRenameReplyFinishesTheMove(t *testing.T) {
	r, _, l := giveUpRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	l.renameAfter = func(src, dst string) {}
	r.finished("H1")
	assertMovedAndRunning(t, r, "/media/TV/a.mkv", "/media/TV")
	noNothingMovedClaim(t, r)
}

// Item 1b. d.directory.set was applied, its reply lost, the queue gave up.
// The files must not be renamed back from under a torrent pointing at dest.
func TestGiveUpAfterALostSetDirectoryReplyKeepsTheMove(t *testing.T) {
	r, _, l := giveUpRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	l.setDirAfter = true
	r.finished("H1")
	assertMovedAndRunning(t, r, "/media/TV/a.mkv", "/media/TV")
	if r.fake.FS.Exists(dl + "/a.mkv") {
		t.Error("the files were renamed back")
	}
	noNothingMovedClaim(t, r)
}

// Item 1c. The same across disks: a verified copy is never deleted while the
// torrent points at it.
func TestGiveUpAfterALostSetDirectoryReplyAcrossDisksKeepsTheVerifiedCopy(t *testing.T) {
	r, _, l := giveUpRig(t)
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	l.setDirAfter = true
	r.finished("H1")
	assertMovedAndRunning(t, r, "/vault/TV/a.mkv", "/vault/TV")
	if !r.fake.FS.Exists(dl + "/a.mkv") {
		t.Error("the original was deleted by a path that did not verify anything")
	}
	if r.fake.FS.Exists("/vault/TV/.agos-moving-H1/a.mkv") {
		t.Error("the copy is still in staging")
	}
	noNothingMovedClaim(t, r)
}

// Item 1d. rtorrent can't be asked where the torrent points: nothing is
// changed, the torrent stays stopped, the row stays, and the problem says so.
func TestGiveUpThatCannotAskRtorrentHoldsEverything(t *testing.T) {
	r, _, l := giveUpRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	l.renameAfter = func(src, dst string) {}
	l.directory = func() error { return errors.New("fault: no") }
	r.finished("H1")
	if got := r.tor("H1"); got.Active {
		t.Error("the torrent was started although nobody knew where its files are")
	}
	if !r.fake.FS.Exists("/media/TV/a.mkv") || r.fake.FS.Exists(dl+"/a.mkv") {
		t.Error("files were touched")
	}
	if _, ok, _ := r.db.Get("moving:H1"); !ok {
		t.Error("the row was cleared")
	}
	p := r.problems()
	if len(p) != 1 || !saysStopped(p[0].Reason) || strings.Contains(p[0].Reason, "Nothing was moved") {
		t.Fatalf("problems = %+v", p)
	}
}

// Item 1e. The facts contradict each other (the files are nowhere): hold.
func TestGiveUpWithTheFilesNowhereHoldsEverything(t *testing.T) {
	r, _, l := giveUpRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	l.renameAfter = func(src, dst string) { r.fake.FS.Remove(dst) }
	r.finished("H1")
	if got := r.tor("H1"); got.Active {
		t.Error("the torrent was started")
	}
	if _, ok, _ := r.db.Get("moving:H1"); !ok {
		t.Error("the row was cleared")
	}
	p := r.problems()
	if len(p) != 1 || !saysStopped(p[0].Reason) || strings.Contains(p[0].Reason, "Nothing was moved") {
		t.Fatalf("problems = %+v", p)
	}
}

// When the checks show nothing moved, give-up rolls back and may say so.
func TestGiveUpAfterARenameThatNeverRanStartsTheTorrentAtTheOriginal(t *testing.T) {
	r, _, _ := giveUpRig(t)
	h := &hiccup{}
	r.m.c = func() RT { h.RT = r.m.c; return h }()
	h.rename = func(src, dst string) error { return scgi.ErrTimeout }
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.finished("H1")
	got := r.tor("H1")
	if !got.Active || got.Directory != dl || !r.fake.FS.Exists(dl+"/a.mkv") {
		t.Fatalf("%+v", got)
	}
	if _, ok, _ := r.db.Get("moving:H1"); ok {
		t.Error("row left")
	}
	p := r.problems()
	if len(p) != 1 || !strings.Contains(p[0].Reason, "Nothing was moved") {
		t.Errorf("problems = %+v", p)
	}
}

// Minor E: no problem promises a tidy-up; it says what is left where.
func TestProblemTextsDoNotPromiseATidyUp(t *testing.T) {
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
	h.removeFn = func(p string) error { return errors.New("fault: rm failed") }
	r.finished("H1")
	p := r.problems()
	if len(p) != 1 {
		t.Fatalf("problems = %+v", p)
	}
	if strings.Contains(strings.ToLower(p[0].Reason), "tidies") || !strings.Contains(p[0].Reason, "/vault/TV/.agos-moving-H1") || !strings.Contains(p[0].Reason, "yourself") {
		t.Errorf("reason = %q: it must name what is left where and say it is the person's to remove", p[0].Reason)
	}
}

// Item 2: recovery that could not finish keeps the row and records a problem,
// once.
func TestSweepKeepsTheRowAndRecordsOneProblemWhenRecoveryCannotFinish(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(l *lost)
	}{
		{"set directory fails", func(l *lost) { l.setDirErr = func() error { return errors.New("fault: no") } }},
		{"start fails", func(l *lost) { l.startErr = func() error { return errors.New("fault: no") } }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &lost{}
			r := newRig(t, rigOpt{wrap: func(c RT) RT { l.RT = c; return l }})
			r.fake.FS.MkdirAll("/media/TV")
			r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false })
			r.fake.FS.Rename(dl+"/a.mkv", "/media/TV/a.mkv")
			r.db.Set("moving:H1", `{"active":true,"src":"/data/dl/a.mkv","dest":"/media/TV"}`)
			tc.fail(l)
			r.m.Sweep()
			r.idle()
			r.m.Sweep()
			r.idle()
			if _, ok, _ := r.db.Get("moving:H1"); !ok {
				t.Error("the row was deleted although recovery did not finish")
			}
			if p := r.problems(); len(p) != 1 {
				t.Errorf("problems = %+v", p)
			}
			if a := r.activity("move_failed"); len(a) != 1 {
				t.Errorf("a problem was recorded again by the second Sweep: %+v", a)
			}
			// When the fault clears, the next Sweep finishes and the row goes.
			l.setDirErr, l.startErr = nil, nil
			r.m.Sweep()
			r.idle()
			if _, ok, _ := r.db.Get("moving:H1"); ok {
				t.Error("the row stayed after recovery worked")
			}
			if got := r.tor("H1"); !got.Active || got.Directory != "/media/TV" {
				t.Errorf("%+v", got)
			}
		})
	}
}

// Item 3: a closed torrent reports no base path.
func TestAStoppedClosedTorrentIsMovedOnTheSameDisk(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false; x.Open = false })
	if got, _ := r.st.Get("H1"); got.BasePath != "" {
		t.Fatalf("the fake should report no base path for a closed download, got %q", got.BasePath)
	}
	r.finished("H1")
	if got := r.tor("H1"); got.Directory != "/media/TV" || got.Active || !r.fake.FS.Exists("/media/TV/a.mkv") || len(r.problems()) != 0 {
		t.Fatalf("%+v problems %+v", got, r.problems())
	}
}

func TestAMoveIsRefusedWhenAClosedTorrentKeepsFilesInTheFolder(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "Pack", "TV", dl, true)
	r.add("H2", "inner", "", dl+"/Pack", false, func(x *fake.T) { x.Active = false; x.Open = false })
	r.finished("H1")
	if !r.fake.FS.Exists(dl+"/Pack/ep1.mkv") || r.calls("d.stop") != 0 {
		t.Error("a folder another (closed) torrent keeps files in was moved")
	}
	if p := r.problems(); len(p) != 1 || !strings.Contains(p[0].Reason, "Other torrents") {
		t.Errorf("problems = %+v", p)
	}
}

func TestAMoveIsRefusedWhenAnotherTorrentsFilesCannotBeLocated(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.Add(fake.T{Hash: "H2", Name: "mystery", Complete: false, Custom: map[string]string{}})
	r.poll()
	r.finished("H1")
	if !r.fake.FS.Exists(dl+"/a.mkv") || r.calls("d.stop") != 0 {
		t.Error("a move went ahead although another torrent's place is unknown")
	}
}

// Item 4: without findmnt nobody can tell a bind mount, so files are copied.
func TestWithoutFindmntTheMoveTakesTheCopyPath(t *testing.T) {
	r := newRig(t)
	r.fake.FS.SetFindmntMissing(true)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.finished("H1")
	if !r.fake.FS.Exists("/media/TV/a.mkv") || r.fake.FS.Exists(dl+"/a.mkv") || len(r.problems()) != 0 {
		t.Fatalf("not moved: %v problems %+v", r.fake.FS.List("/media/TV"), r.problems())
	}
	if r.calls("execute.throw.bg") != 1 {
		t.Error("the files were not copied")
	}
	for _, c := range r.fake.CallLog() {
		if len(c.Args) > 1 && c.Args[1] == "mv" && strings.HasPrefix(c.Args[len(c.Args)-2].(string), dl) {
			t.Errorf("mv ran on the original: %v", c.Args)
		}
	}
}

// Minor F: the marker is read before the tree stats, so stats read after the
// marker are the copy's final ones.
func TestThePollReadsTheMarkerBeforeTheTreeStats(t *testing.T) {
	l := &lost{}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { l.RT = c; return l }})
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "Show", "TV", dl, true)
	r.fake.FS.SetCopyHook(func(src, dst string) error { time.Sleep(15 * time.Millisecond); return nil })
	r.finished("H1")
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for i, e := range l.log {
		if e == "stats" {
			n++
			if i == 0 || l.log[i-1] != "marker" {
				t.Fatalf("a tree-stats read was not preceded by a marker read: %v", l.log)
			}
		}
	}
	if n == 0 {
		t.Fatal("no stats were read")
	}
}

// saysStopped: the words say the torrent itself is left stopped (not just that
// rtorrent "stopped answering").
func saysStopped(reason string) bool {
	return strings.Contains(reason, "left stopped") || strings.Contains(reason, "is stopped")
}
