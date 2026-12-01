package mover

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/state"
)

const dl = "/data/dl"

// fastClock makes the queue's retry back-off instant.
type fastClock struct{}

func (fastClock) Now() time.Time { return time.Now() }
func (fastClock) After(time.Duration) <-chan time.Time {
	c := make(chan time.Time, 1)
	c <- time.Now()
	return c
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

// flaky wraps the client: after a named call has really happened it can answer
// with a timeout instead, as a reply lost on the wire would.
type flaky struct {
	RT
	mu    sync.Mutex
	times map[string]int
}

func (f *flaky) lose(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.times[name] > 0 {
		f.times[name]--
		return scgi.ErrTimeout
	}
	return nil
}
func (f *flaky) Stop(ctx context.Context, h string) error {
	if err := f.RT.Stop(ctx, h); err != nil {
		return err
	}
	return f.lose("Stop")
}
func (f *flaky) CopyTree(ctx context.Context, a, b, marker string) error {
	if err := f.RT.CopyTree(ctx, a, b, marker); err != nil {
		return err
	}
	return f.lose("CopyTree")
}
func (f *flaky) RenameNoClobber(ctx context.Context, a, b string) error {
	if err := f.RT.RenameNoClobber(ctx, a, b); err != nil {
		return err
	}
	return f.lose("RenameNoClobber")
}
func (f *flaky) SetDirectory(ctx context.Context, h, d string) error {
	if err := f.RT.SetDirectory(ctx, h, d); err != nil {
		return err
	}
	return f.lose("SetDirectory")
}
func (f *flaky) RemoveTree(ctx context.Context, p string) error {
	if err := f.RT.RemoveTree(ctx, p); err != nil {
		return err
	}
	return f.lose("RemoveTree")
}

// gate holds every call to rtorrent until it is opened.
type gate struct {
	RT
	open chan struct{}
}

func (g *gate) wait() { <-g.open }
func (g *gate) Exists(ctx context.Context, p string) (bool, error) {
	g.wait()
	return g.RT.Exists(ctx, p)
}
func (g *gate) DefaultDir(ctx context.Context) (string, error) {
	g.wait()
	return g.RT.DefaultDir(ctx)
}
func (g *gate) SetLabel(ctx context.Context, h, l string) error {
	g.wait()
	return g.RT.SetLabel(ctx, h, l)
}

type rig struct {
	t      *testing.T
	fake   *fake.Server
	client *rt.Client
	db     *db.DB
	st     *state.Store
	q      *queue.Queue
	m      *Mover
	clock  *testClock
	rtc    RT
}

type rigOpt struct {
	wrap    func(RT) RT
	clock   queue.Clock
	timeout time.Duration // how long a call to rtorrent may take; 2 s if zero
}

func newRig(t *testing.T, o ...rigOpt) *rig {
	t.Helper()
	f := fake.New(t)
	f.SetDefaultDir(dl)
	// /data and /media are on one filesystem (the root mount, device 1);
	// /vault is another disk. A bind mount of device 1 is added by the tests
	// that need one.
	f.FS.Mount("/", 1)
	f.FS.Mount("/vault", 2)
	f.FS.MkdirAll("/media")
	f.FS.MkdirAll(dl)
	f.FS.SetDisk("/", 1_000_000, 900_000)
	f.FS.SetDisk("/vault", 1_000_000, 900_000)
	network, address := f.Addr()
	timeout := 2 * time.Second
	for _, x := range o {
		if x.timeout != 0 {
			timeout = x.timeout
		}
	}
	client := rt.New(&scgi.Transport{Network: network, Address: address, Timeout: timeout})
	client.Protect(dl)
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	clk := &testClock{t: time.Unix(1_700_000_000, 0)}
	st := state.New(client, d, clk.Now)
	var qc queue.Clock = queue.RealClock{}
	var rtc RT = client
	for _, x := range o {
		if x.clock != nil {
			qc = x.clock
		}
		if x.wrap != nil {
			rtc = x.wrap(rtc)
		}
	}
	q := queue.New(qc)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	m := New(rtc, st, q, d, WithClock(clk.Now), WithPoll(2*time.Millisecond, 40),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(func() { cancel(); <-done; f.FS.WaitCopies(); d.Close() })
	return &rig{t: t, fake: f, client: client, db: d, st: st, q: q, m: m, clock: clk, rtc: rtc}
}

// enable turns the mover on with /media as its base, without a sweep.
func (r *rig) enable(base string, overrides map[string]string) {
	r.t.Helper()
	if err := r.m.Configure(base, overrides); err != nil {
		r.t.Fatal(err)
	}
	if err := r.db.Set(keyEnabled, "1"); err != nil {
		r.t.Fatal(err)
	}
}

// add puts a finished torrent and its data on the fake and polls it in.
func (r *rig) add(hash, name, label, parent string, multi bool, mod ...func(*fake.T)) {
	r.t.Helper()
	tt := fake.T{Hash: hash, Name: name, Custom: map[string]string{"1": label}, Complete: true, Active: true,
		Size: 300, Done: 300}
	base := parent + "/" + name
	tt.BasePath, tt.Multi = base, multi
	if multi {
		tt.Directory = base
		r.fake.FS.WriteFile(base+"/ep1.mkv", 100)
		r.fake.FS.WriteFile(base+"/sub/ep2.mkv", 200)
	} else {
		tt.Directory = parent
		r.fake.FS.WriteFile(base, 300)
	}
	for _, f := range mod {
		f(&tt)
	}
	r.fake.Add(tt)
	r.poll()
}

func (r *rig) poll() { r.st.Poll(context.Background()) }

// idle waits until the queue has nothing pending or running.
func (r *rig) idle() {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.q.Pending()) == 0 {
			r.poll()
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	r.t.Fatalf("the queue never went idle: %+v", r.q.Pending())
}

func (r *rig) tor(hash string) fake.T {
	r.t.Helper()
	x, ok := r.fake.Torrent(hash)
	if !ok {
		r.t.Fatalf("no torrent %s", hash)
	}
	return x
}

func (r *rig) problems() []db.Problem {
	r.t.Helper()
	p, err := r.db.OpenProblems()
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *rig) activity(kind string) []db.Activity {
	r.t.Helper()
	a, err := r.db.ListActivity(0, 100, []string{kind})
	if err != nil {
		r.t.Fatal(err)
	}
	return a
}

func (r *rig) calls(method string) int {
	n := 0
	for _, c := range r.fake.Calls() {
		if c == method {
			n++
		}
	}
	return n
}

// removed lists the paths every rm -rf was given.
func (r *rig) removed() []string {
	var out []string
	for _, c := range r.fake.CallLog() {
		if c.Method == "execute.throw" && len(c.Args) == 5 && c.Args[1] == "rm" {
			out = append(out, c.Args[4].(string))
		}
	}
	return out
}

func (r *rig) finished(hash string) {
	r.t.Helper()
	t, ok := r.st.Get(hash)
	if !ok {
		r.t.Fatalf("store has no %s", hash)
	}
	r.m.HandleFinished(t)
	r.idle()
}

func TestFinishedSingleFileMovesToItsLabelFolder(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "Show.S01E01.mkv", "TV", dl, false)

	r.finished("H1")

	if !r.fake.FS.Exists("/media/TV/Show.S01E01.mkv") || r.fake.FS.Exists(dl+"/Show.S01E01.mkv") {
		t.Fatalf("data not moved: %v %v", r.fake.FS.List("/media/TV"), r.fake.FS.List(dl))
	}
	if got := r.tor("H1"); got.Directory != "/media/TV" {
		t.Errorf("directory = %q", got.Directory)
	}
	if n := r.calls("d.check_hash"); n != 0 {
		t.Errorf("%d rechecks were sent", n)
	}
	if got := r.tor("H1"); !got.Active {
		t.Error("the torrent was not started again")
	}
	if a := r.activity("moved"); len(a) != 1 || a[0].Hash != "H1" {
		t.Errorf("moved activity = %+v", a)
	}
	if len(r.problems()) != 0 {
		t.Errorf("problems: %+v", r.problems())
	}
	if got, _ := r.st.Get("H1"); got.Status == client.StatusMoving {
		t.Error("still marked moving")
	}
}

func TestFinishedMultiFileTorrentMovesWholeFolder(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/Movies")
	r.enable("/media", nil)
	r.add("H1", "Film.2024", "Movies", dl, true)
	r.finished("H1")
	for _, p := range []string{"/media/Movies/Film.2024/ep1.mkv", "/media/Movies/Film.2024/sub/ep2.mkv"} {
		if !r.fake.FS.Exists(p) {
			t.Errorf("%s missing", p)
		}
	}
	if r.fake.FS.Exists(dl + "/Film.2024") {
		t.Error("source folder left behind")
	}
	if got := r.tor("H1"); got.Directory != "/media/Movies/Film.2024" || r.calls("d.check_hash") != 0 {
		t.Errorf("directory %q, rechecks %d", got.Directory, r.calls("d.check_hash"))
	}
}

func TestMakesTheLabelFolderWhenItsParentExists(t *testing.T) {
	r := newRig(t)
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "New", dl, false)
	r.finished("H1")
	if !r.fake.FS.Exists("/media/New/a.mkv") {
		t.Fatal("not moved into a folder made on the way")
	}
}

func TestMissingParentFolderFailsWithAPlainReason(t *testing.T) {
	r := newRig(t)
	r.enable("/media/deep/er", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.finished("H1")
	if !r.fake.FS.Exists(dl+"/a.mkv") || r.fake.FS.Exists("/media/deep") {
		t.Fatal("something was made or moved")
	}
	p := r.problems()
	if len(p) != 1 || p[0].Kind != "move_failed" || p[0].Hash != "H1" ||
		p[0].Reason != "The folder /media/deep/er doesn't exist" {
		t.Fatalf("problems = %+v", p)
	}
	if a := r.activity("move_failed"); len(a) != 1 {
		t.Errorf("activity = %+v", a)
	}
}

func TestNameCollisionLeavesEverythingAsItWas(t *testing.T) {
	r := newRig(t)
	r.fake.FS.WriteFile("/media/TV/a.mkv", 5) // someone else's file
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.finished("H1")
	if n, _ := r.fake.FS.Size("/media/TV/a.mkv"); n != 5 {
		t.Error("the other file was overwritten")
	}
	if !r.fake.FS.Exists(dl + "/a.mkv") {
		t.Error("source gone")
	}
	if got := r.tor("H1"); got.Directory != dl {
		t.Errorf("directory changed to %q", got.Directory)
	}
	if r.calls("d.directory.set") != 0 {
		t.Error("directory was touched")
	}
	p := r.problems()
	if len(p) != 1 || p[0].Reason != "Something with this name is already there" {
		t.Fatalf("problems = %+v", p)
	}
	// A later success resolves the problem.
	r.fake.FS.Remove("/media/TV/a.mkv")
	r.finished("H1")
	if len(r.problems()) != 0 || !r.fake.FS.Exists("/media/TV/a.mkv") {
		t.Errorf("retry: problems %+v", r.problems())
	}
}

func TestRenameFailureRestoresTheDirectory(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetMvHook(func(fs *fake.FS, src, dst string) bool {
		fs.WriteFile(dst, 1) // appears while mv runs
		return false
	})
	r.finished("H1")
	if got := r.tor("H1"); got.Directory != dl || !got.Active {
		t.Fatalf("directory = %q active %v, want %q and running again", got.Directory, got.Active, dl)
	}
	if !r.fake.FS.Exists(dl + "/a.mkv") {
		t.Error("source lost")
	}
	if len(r.problems()) != 1 {
		t.Errorf("problems = %+v", r.problems())
	}
}

func TestNothingMovesWhileDisabled(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	if err := r.m.Configure("/media", nil); err != nil {
		t.Fatal(err)
	}
	r.add("H1", "a.mkv", "TV", dl, false)
	r.m.HandleFinished(mustGet(t, r, "H1"))
	r.m.Sweep()
	r.idle()
	if !r.fake.FS.Exists(dl+"/a.mkv") || r.calls("d.directory.set") != 0 {
		t.Fatal("moved while disabled")
	}
	// The default setting is off.
	if r.m.Settings().Enabled {
		t.Error("enabled by default")
	}
}

func mustGet(t *testing.T, r *rig, h string) client.Torrent {
	t.Helper()
	x, ok := r.st.Get(h)
	if !ok {
		t.Fatalf("no %s", h)
	}
	return x
}

func TestSweepMovesWhatFinishedWhileAgosWasNotRunning(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.fake.FS.MkdirAll("/media/Movies")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.add("H2", "b.mkv", "", dl, false)                                                            // no label: stays
	r.add("H3", "c.mkv", "Movies", "/data/other", false)                                           // elsewhere: stays
	r.add("H4", "d.mkv", "Movies", dl, false, func(x *fake.T) { x.Complete = false; x.Done = 10 }) // unfinished
	r.m.Sweep()
	r.idle()
	if !r.fake.FS.Exists("/media/TV/a.mkv") {
		t.Error("H1 not moved")
	}
	for _, p := range []string{dl + "/b.mkv", "/data/other/c.mkv", dl + "/d.mkv"} {
		if !r.fake.FS.Exists(p) {
			t.Errorf("%s moved but should not have", p)
		}
	}
}

func TestRelabelAnUnlabelledFinishedTorrentMovesIt(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "", dl, false)
	tok, err := r.m.Relabel("H1", "TV")
	if err != nil || len(tok) < 32 {
		t.Fatalf("token %q, %v", tok, err)
	}
	r.idle()
	if r.tor("H1").Custom["1"] != "TV" || !r.fake.FS.Exists("/media/TV/a.mkv") {
		t.Fatalf("label %q, TV folder %v", r.tor("H1").Custom["1"], r.fake.FS.List("/media/TV"))
	}
	if a := r.activity("labelled"); len(a) != 1 || a[0].Detail != "TV" {
		t.Errorf("labelled = %+v", a)
	}
	tok2, _ := r.m.Relabel("H1", "TV")
	if tok2 == tok {
		t.Error("tokens repeat")
	}
}

func TestRelabelBetweenLabelFoldersMovesAndUndoPutsEverythingBack(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.fake.FS.MkdirAll("/media/Movies")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", "/media/TV", false)

	tok, err := r.m.Relabel("H1", "Movies")
	if err != nil {
		t.Fatal(err)
	}
	r.idle()
	if r.tor("H1").Custom["1"] != "Movies" || !r.fake.FS.Exists("/media/Movies/a.mkv") || r.fake.FS.Exists("/media/TV/a.mkv") {
		t.Fatalf("forward: label %q", r.tor("H1").Custom["1"])
	}
	if err := r.m.Undo(tok); err != nil {
		t.Fatal(err)
	}
	r.idle()
	if got := r.tor("H1"); got.Custom["1"] != "TV" || got.Directory != "/media/TV" ||
		!r.fake.FS.Exists("/media/TV/a.mkv") || r.fake.FS.Exists("/media/Movies/a.mkv") {
		t.Fatalf("undo: label %q dir %q", got.Custom["1"], got.Directory)
	}
	if err := r.m.Undo(tok); !errors.Is(err, ErrUnknownUndo) {
		t.Errorf("second undo: %v", err)
	}
}

func TestUndoQueuedBeforeTheForwardMoveRunsReversesItInOrder(t *testing.T) {
	g := &gate{open: make(chan struct{})}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { g.RT = c; return g }})
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "", dl, false)
	tok, err := r.m.Relabel("H1", "TV") // queued, blocked behind the gate
	if err != nil {
		t.Fatal(err)
	}
	if err := r.m.Undo(tok); err != nil {
		t.Fatal(err)
	}
	close(g.open)
	r.idle()
	if got := r.tor("H1"); got.Custom["1"] != "" || got.Directory != dl || !r.fake.FS.Exists(dl+"/a.mkv") || r.fake.FS.Exists("/media/TV/a.mkv") {
		t.Fatalf("undo did not cancel the forward move: %+v", got)
	}
}

func TestUndoExpiresAfterTenMinutes(t *testing.T) {
	r := newRig(t)
	r.add("H1", "a.mkv", "TV", "/data/other", false)
	tok, _ := r.m.Relabel("H1", "Movies")
	r.idle()
	if r.tor("H1").Custom["1"] != "Movies" {
		t.Fatal("not relabelled")
	}
	r.clock.Advance(10*time.Minute + time.Second)
	if err := r.m.Undo(tok); !errors.Is(err, ErrUnknownUndo) {
		t.Fatalf("expired token: %v", err)
	}
	if err := r.m.Undo("nonsense"); !errors.Is(err, ErrUnknownUndo) {
		t.Errorf("unknown token: %v", err)
	}
	tok, _ = r.m.Relabel("H1", "TV")
	r.idle()
	r.clock.Advance(9 * time.Minute)
	if err := r.m.Undo(tok); err != nil {
		t.Errorf("a token inside its 10 minutes: %v", err)
	}
	r.idle()
	if r.tor("H1").Custom["1"] != "Movies" {
		t.Error("undo did not restore the label")
	}
}

func TestRelabelOfATorrentInAnUnrelatedFolderOnlyChangesTheLabel(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "Old", "/data/other", false)
	tok, err := r.m.Relabel("H1", "TV")
	if err != nil {
		t.Fatal(err)
	}
	r.idle()
	if got := r.tor("H1"); got.Custom["1"] != "TV" || got.Directory != "/data/other" || !r.fake.FS.Exists("/data/other/a.mkv") {
		t.Fatalf("%+v", got)
	}
	if r.calls("d.directory.set") != 0 {
		t.Error("directory touched")
	}
	// Undo of a label-only change is a label-only change.
	r.m.Undo(tok)
	r.idle()
	if got := r.tor("H1"); got.Custom["1"] != "Old" || got.Directory != "/data/other" {
		t.Errorf("after undo: %+v", got)
	}
}

func TestRelabelWhileDisabledOnlyChangesTheLabel(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.m.Configure("/media", nil)
	r.add("H1", "a.mkv", "", dl, false)
	r.m.Relabel("H1", "TV")
	r.idle()
	if r.tor("H1").Custom["1"] != "TV" || !r.fake.FS.Exists(dl+"/a.mkv") {
		t.Fatal("moved while disabled")
	}
}

func TestMoveToWorksEvenWhileDisabled(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/Keep")
	r.add("H1", "a.mkv", "", dl, false)
	if err := r.m.MoveTo("H1", "/media/Keep"); err != nil {
		t.Fatal(err)
	}
	r.idle()
	if !r.fake.FS.Exists("/media/Keep/a.mkv") || r.tor("H1").Directory != "/media/Keep" {
		t.Fatal("not moved")
	}
}

func TestMoveToRefusesWhatItShould(t *testing.T) {
	r := newRig(t)
	r.add("H1", "a.mkv", "", dl, false)
	r.add("H2", "b.mkv", "", dl, false, func(x *fake.T) { x.Complete = false })
	r.add("H3", "tree", "", dl, true)
	for name, tc := range map[string]struct{ hash, dir string }{
		"relative":        {"H1", "media/Keep"},
		"root":            {"H1", "/"},
		"unknown torrent": {"NOPE", "/media/Keep"},
		"already there":   {"H1", dl},
		"incomplete":      {"H2", "/media/Keep"},
		"inside its own":  {"H3", dl + "/tree/sub"},
		"its own folder":  {"H3", dl + "/tree"},
		"dot dot":         {"H1", "/media/../data/x/.."},
	} {
		if err := r.m.MoveTo(tc.hash, tc.dir); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if len(r.q.Pending()) != 0 {
		t.Errorf("something was enqueued: %+v", r.q.Pending())
	}
}

func TestAMoveIsRefusedWhenAnotherTorrentKeepsFilesInTheSameFolder(t *testing.T) {
	g := &gate{open: make(chan struct{})}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { g.RT = c; return g }})
	r.fake.FS.MkdirAll("/media/Keep")
	r.add("H1", "Pack", "", dl, true)
	r.add("H2", "Pack/ep1.mkv", "", dl, false) // another torrent inside H1's folder
	err := r.m.MoveTo("H1", "/media/Keep")
	if err == nil || !strings.Contains(err.Error(), "Other torrents keep files in the same folder") {
		t.Fatalf("request time: %v", err)
	}
	// Also refused when it only shows up after the request was accepted.
	r.fake.Remove("H2")
	r.poll()
	if err := r.m.MoveTo("H1", "/media/Keep"); err != nil {
		t.Fatal(err)
	}
	r.fake.Add(fake.T{Hash: "H2", Name: "ep1.mkv", Directory: dl + "/Pack", BasePath: dl + "/Pack/ep1.mkv", Complete: true, Custom: map[string]string{}})
	r.poll()
	close(g.open) // the queued move runs only now, and finds the newcomer
	r.idle()
	if !r.fake.FS.Exists(dl+"/Pack/ep1.mkv") || r.fake.FS.Exists("/media/Keep/Pack") {
		t.Fatal("moved despite the shared folder")
	}
	p := r.problems()
	if len(p) != 1 || !strings.Contains(p[0].Reason, "Other torrents keep files in the same folder") {
		t.Fatalf("problems = %+v", p)
	}
}

func TestCrossDeviceMoveStopsCopiesRenamesRemovesAndRestarts(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "Show", "TV", dl, true)

	seen := make(chan struct{})
	release := make(chan struct{})
	r.fake.FS.SetCopyHook(func(src, dst string) error {
		close(seen)
		<-release
		return nil
	})
	r.m.HandleFinished(mustGet(t, r, "H1"))
	<-seen
	// While the copy runs: the torrent is stopped, marked moving, and a row
	// says how to undo the stop if Agos dies now.
	waitFor(t, func() bool { return !r.tor("H1").Active })
	if got, _ := r.st.Get("H1"); got.Status != client.StatusMoving {
		t.Errorf("status = %s", got.Status)
	}
	if !r.m.Moving("H1") {
		t.Error("Moving = false while moving")
	}
	row, ok, _ := r.db.Get("moving:H1")
	if !ok || !strings.Contains(row, `"active":true`) || !strings.Contains(row, "/vault/TV") || !strings.Contains(row, dl+"/Show") {
		t.Errorf("row = %q, %v", row, ok)
	}
	if !r.fake.FS.Exists("/data/dl/Show") {
		t.Error("source disappeared before the copy ended")
	}
	if err := r.m.MoveTo("H1", "/vault/Other"); !errors.Is(err, ErrMoving) {
		t.Errorf("MoveTo while moving: %v", err)
	}
	if _, err := r.m.Relabel("H1", "X"); !errors.Is(err, ErrMoving) {
		t.Errorf("Relabel while moving: %v", err)
	}
	close(release)
	r.idle()

	if !r.fake.FS.Exists("/vault/TV/Show/ep1.mkv") || !r.fake.FS.Exists("/vault/TV/Show/sub/ep2.mkv") {
		t.Fatalf("copy missing: %v", r.fake.FS.List("/vault/TV"))
	}
	if r.fake.FS.Exists(dl + "/Show") {
		t.Error("source not removed")
	}
	got := r.tor("H1")
	if got.Directory != "/vault/TV/Show" || !got.Active {
		t.Errorf("after: dir %q active %v", got.Directory, got.Active)
	}
	if n := r.fake.FS.List("/vault/TV"); !slices.Equal(n, []string{"Show"}) {
		t.Errorf("leftovers in the destination: %v", n)
	}
	// The only things ever deleted: the old copy of the data.
	if rm := r.removed(); !slices.Equal(rm, []string{"/vault/TV/.agos-moving-H1", dl + "/Show"}) && !slices.Equal(rm, []string{dl + "/Show", "/vault/TV/.agos-moving-H1"}) {
		t.Errorf("rm -rf was run on %v", rm)
	}
	if _, ok, _ := r.db.Get("moving:H1"); ok {
		t.Error("row left behind")
	}
	if r.calls("d.check_hash") != 0 {
		t.Error("recheck sent")
	}
	if got, _ := r.st.Get("H1"); got.Status == client.StatusMoving {
		t.Error("still moving")
	}
	if a := r.activity("moved"); len(a) != 1 {
		t.Errorf("moved = %+v", a)
	}
}

func TestCrossDeviceMoveLeavesAStoppedTorrentStopped(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false })
	r.finished("H1")
	if got := r.tor("H1"); got.Active || got.Directory != "/vault/TV" || !r.fake.FS.Exists("/vault/TV/a.mkv") {
		t.Fatalf("%+v", got)
	}
}

func TestCrossDeviceCopyThatTakesSeveralPollsStillSucceeds(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetCopyHook(func(src, dst string) error { time.Sleep(30 * time.Millisecond); return nil })
	r.finished("H1")
	if !r.fake.FS.Exists("/vault/TV/a.mkv") || r.fake.FS.Exists(dl+"/a.mkv") || len(r.problems()) != 0 {
		t.Fatalf("problems %+v", r.problems())
	}
}

func assertSourceIntactAndRunning(t *testing.T, r *rig, srcFile, wantDir string) {
	t.Helper()
	if !r.fake.FS.Exists(srcFile) {
		t.Error("the source was lost")
	}
	got := r.tor("H1")
	if !got.Active || got.Directory != wantDir {
		t.Errorf("torrent: active %v dir %q", got.Active, got.Directory)
	}
	for _, p := range r.removed() {
		if p == srcFile || p == dl || p == dl+"/Show" {
			t.Errorf("the source %s was deleted", p)
		}
	}
	if left := r.fake.FS.List("/vault/TV"); len(left) != 0 {
		t.Errorf("partial copy left: %v", left)
	}
	if _, ok, _ := r.db.Get("moving:H1"); ok {
		t.Error("row left behind")
	}
	if p := r.problems(); len(p) != 1 || p[0].Kind != "move_failed" {
		t.Errorf("problems = %+v", p)
	}
	if got, _ := r.st.Get("H1"); got.Status == client.StatusMoving {
		t.Error("still moving")
	}
}

func TestFailedCopyLeavesTheSourceIntactAndTheTorrentRunning(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetCopyHook(func(src, dst string) error { return errors.New("disk full") })
	r.finished("H1")
	assertSourceIntactAndRunning(t, r, dl+"/a.mkv", dl)
}

func TestACopyThatComesOutShortIsAFailedCopy(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "Show", "TV", dl, true)
	r.fake.FS.SetCopyAfter(func(fs *fake.FS, src, dst string) {
		fs.WriteFile(dst+"/sub/ep2.mkv", 150) // 50 bytes short
	})
	r.finished("H1")
	assertSourceIntactAndRunning(t, r, dl+"/Show/sub/ep2.mkv", dl+"/Show")
	if n, _ := r.fake.FS.Size(dl + "/Show/sub/ep2.mkv"); n != 200 {
		t.Errorf("source file changed: %d", n)
	}
}

func TestCrossDeviceNeedsRoomOnTheDestination(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.fake.FS.SetDisk("/vault", 1_000_000, 0)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.finished("H1")
	if r.calls("execute.throw.bg") != 0 || !r.tor("H1").Active || !r.fake.FS.Exists(dl+"/a.mkv") {
		t.Fatal("copy started without room")
	}
	if p := r.problems(); len(p) != 1 || !strings.Contains(p[0].Reason, "room") {
		t.Errorf("problems = %+v", p)
	}
}

func TestAStaleCopyFolderForTheSameTorrentIsClearedFirst(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.fake.FS.WriteFile("/vault/TV/.agos-moving-H1/a.mkv", 1) // a dead run's partial copy
	r.add("H1", "a.mkv", "TV", dl, false)
	r.finished("H1")
	if n, _ := r.fake.FS.Size("/vault/TV/a.mkv"); n != 300 || len(r.problems()) != 0 {
		t.Fatalf("size %d problems %+v", n, r.problems())
	}
}

func TestSourceThatHoldsAProtectedPathIsNeverDeleted(t *testing.T) {
	r := newRig(t)
	r.client.Protect(dl + "/Show/keep")
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "Show", "TV", dl, true)
	r.finished("H1")
	if !r.fake.FS.Exists(dl+"/Show/ep1.mkv") || !r.fake.FS.Exists("/vault/TV/Show/ep1.mkv") {
		t.Fatal("expected both copies to remain")
	}
	for _, p := range r.removed() {
		if p == dl+"/Show" {
			t.Fatal("the protected source was deleted")
		}
	}
	got := r.tor("H1")
	if got.Directory != "/vault/TV/Show" || !got.Active {
		t.Errorf("torrent: %+v", got)
	}
	if a := r.activity("moved"); len(a) != 1 || !strings.Contains(a[0].Detail, dl+"/Show") {
		t.Errorf("moved = %+v (should say where the original was left)", a)
	}
}

func TestNeverRemovesDestinationBaseOrDownloadFolders(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "a.mkv", "TV", dl, false)
	r.add("H2", "b.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false })
	r.fake.FS.SetCopyHook(func(src, dst string) error { return errors.New("no") })
	r.m.HandleFinished(mustGet(t, r, "H1"))
	r.idle()
	r.fake.FS.SetCopyHook(nil)
	r.m.HandleFinished(mustGet(t, r, "H2"))
	r.idle()
	for _, p := range r.removed() {
		for _, bad := range []string{"/vault", "/vault/TV", dl, "/data"} {
			if p == bad {
				t.Errorf("rm -rf %s", p)
			}
		}
	}
}

func TestMoveSurvivesRepliesLostToTimeouts(t *testing.T) {
	for _, call := range []string{"SetDirectory", "RenameNoClobber"} {
		fl := &flaky{times: map[string]int{call: 1}}
		r := newRig(t, rigOpt{clock: fastClock{}, wrap: func(c RT) RT { fl.RT = c; return fl }})
		r.fake.FS.MkdirAll("/media/TV")
		r.enable("/media", nil)
		r.add("H1", "a.mkv", "TV", dl, false)
		r.finished("H1")
		if !r.fake.FS.Exists("/media/TV/a.mkv") || r.fake.FS.Exists(dl+"/a.mkv") || r.tor("H1").Directory != "/media/TV" {
			t.Errorf("%s lost: data %v dir %q", call, r.fake.FS.List("/media/TV"), r.tor("H1").Directory)
		}
		if len(r.problems()) != 0 {
			t.Errorf("%s lost: problems %+v", call, r.problems())
		}
		if r.calls("d.directory.set") > 2 || len(r.activity("moved")) != 1 {
			t.Errorf("%s lost: %d directory sets, moved %d", call, r.calls("d.directory.set"), len(r.activity("moved")))
		}
	}
}

func TestCrossDeviceMoveSurvivesRepliesLostToTimeouts(t *testing.T) {
	for _, call := range []string{"Stop", "CopyTree", "RenameNoClobber", "SetDirectory", "RemoveTree"} {
		fl := &flaky{times: map[string]int{call: 1}}
		r := newRig(t, rigOpt{clock: fastClock{}, wrap: func(c RT) RT { fl.RT = c; return fl }})
		r.enable("/vault", nil)
		r.fake.FS.MkdirAll("/vault/TV")
		r.add("H1", "Show", "TV", dl, true)
		r.finished("H1")
		got := r.tor("H1")
		if !r.fake.FS.Exists("/vault/TV/Show/sub/ep2.mkv") || r.fake.FS.Exists(dl+"/Show") || got.Directory != "/vault/TV/Show" || !got.Active {
			t.Errorf("%s lost: dir %q active %v", call, got.Directory, got.Active)
		}
		if p := r.problems(); len(p) != 0 {
			t.Errorf("%s lost: problems %+v", call, p)
		}
		if n := r.fake.FS.List("/vault/TV"); !slices.Equal(n, []string{"Show"}) {
			t.Errorf("%s lost: leftovers %v", call, n)
		}
		if _, ok, _ := r.db.Get("moving:H1"); ok {
			t.Errorf("%s lost: row left", call)
		}
	}
}

func TestATorrentThatVanishesMidMoveLeavesNoMarkAndNoMess(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "a.mkv", "TV", dl, false)
	r.add("H2", "other", "", "/data/elsewhere", false) // so the list does not shrink to nothing, which the poller distrusts
	seen, release := make(chan struct{}), make(chan struct{})
	r.fake.FS.SetCopyHook(func(src, dst string) error { close(seen); <-release; return nil })
	r.m.HandleFinished(mustGet(t, r, "H1"))
	<-seen
	r.fake.Remove("H1") // the user removed it in another client
	r.poll()
	close(release)
	r.idle()
	if r.m.Moving("H1") {
		t.Error("still moving")
	}
	r.fake.Add(fake.T{Hash: "H1", Name: "a.mkv", Directory: dl, BasePath: dl + "/a.mkv", Complete: true, Custom: map[string]string{}})
	r.poll()
	if got, _ := r.st.Get("H1"); got.Status == client.StatusMoving {
		t.Error("a mark outlived the torrent")
	}
	if _, ok, _ := r.db.Get("moving:H1"); ok {
		t.Errorf("row left behind: problems %+v", r.problems())
	}
}

func TestSweepFirstUndoesWhatACrashedMoveLeft(t *testing.T) {
	r := newRig(t)
	r.enable("/vault", nil)
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false })
	// A crash left: the torrent stopped, a partial copy, and the row.
	r.fake.FS.WriteFile("/vault/TV/.agos-moving-H1/a.mkv", 12)
	r.db.Set("moving:H1", `{"active":true,"src":"/data/dl/a.mkv","dest":"/vault/TV"}`)
	// And a row for a torrent that has since moved elsewhere: not restarted.
	r.add("H2", "b.mkv", "TV", "/data/other", false, func(x *fake.T) { x.Active = false })
	r.fake.FS.WriteFile("/vault/TV/.agos-moving-H2/b.mkv", 1)
	r.db.Set("moving:H2", `{"active":true,"src":"/data/dl/b.mkv","dest":"/vault/TV"}`)

	r.m.Sweep()
	r.idle()

	if r.fake.FS.Exists("/vault/TV/.agos-moving-H1") {
		t.Error("H1's partial copy left")
	}
	// H2's files are nowhere (not at src, not at dest): the facts contradict,
	// so nothing is touched, not even the staging folder, which might be all
	// there is. The row stays and one problem says so.
	if !r.fake.FS.Exists("/vault/TV/.agos-moving-H2") {
		t.Error("H2's staging folder was deleted although the files are nowhere else")
	}
	if got := r.tor("H2"); got.Active {
		t.Error("H2 was started although its files could not be found")
	}
	rows, _ := r.db.ListSettings("moving:")
	if _, ok := rows["moving:H2"]; !ok || len(rows) != 1 {
		t.Errorf("rows = %v, want only H2's", rows)
	}
	if p := r.problems(); len(p) != 1 || p[0].Hash != "H2" {
		t.Errorf("problems = %+v", p)
	}
	// H1 was started by the leftover handling, then (it is eligible again) moved.
	if got := r.tor("H1"); !got.Active || got.Directory != "/vault/TV" || !r.fake.FS.Exists("/vault/TV/a.mkv") {
		t.Errorf("H1: %+v", got)
	}
}

func TestNoHandlerWaitsOnRtorrent(t *testing.T) {
	g := &gate{open: make(chan struct{})}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { g.RT = c; return g }})
	t.Cleanup(func() {
		select {
		case <-g.open:
		default:
			close(g.open)
		}
	})
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.add("H2", "b.mkv", "", dl, false)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tok, err := r.m.Relabel("H2", "TV")
		if err != nil {
			t.Errorf("Relabel: %v", err)
		}
		if err := r.m.Undo(tok); err != nil {
			t.Errorf("Undo: %v", err)
		}
		if err := r.m.MoveTo("H1", "/media/TV"); err != nil {
			t.Errorf("MoveTo: %v", err)
		}
		r.m.Preview()
		r.m.Moving("H1")
		r.m.HandleFinished(mustGet(t, r, "H1"))
		r.m.Sweep()
		if err := r.m.Enable(); err != nil {
			t.Errorf("Enable: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a handler waited on rtorrent")
	}
}

func TestPreviewCountsWhatSwitchingOnWouldMove(t *testing.T) {
	r := newRig(t)
	r.m.Configure("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.add("H2", "b.mkv", "Movies", dl, false)
	r.add("H3", "c.mkv", "", dl, false)
	r.add("H4", "d.mkv", "TV", "/data/other", false)
	if _, _, ready := r.m.PreviewWith(r.m.Settings()); ready {
		t.Fatal("ready before the download folder is known")
	}
	r.m.Sweep() // learns the download folder
	r.idle()
	n, b, ready := r.m.PreviewWith(r.m.Settings())
	if !ready || n != 2 || b != 600 {
		t.Errorf("preview = %d, %d, %v", n, b, ready)
	}
	if r.fake.FS.Exists("/media/TV/a.mkv") {
		t.Error("a preview moved something")
	}
}

func TestConfigureValidates(t *testing.T) {
	r := newRig(t)
	for name, tc := range map[string]struct {
		base string
		o    map[string]string
	}{
		"relative base":     {"media", nil},
		"root base":         {"/", nil},
		"relative override": {"/media", map[string]string{"TV": "tv"}},
		"override root":     {"/media", map[string]string{"TV": "/"}},
		"unsafe label":      {"/media", map[string]string{"a/b": "/x"}},
	} {
		if err := r.m.Configure(tc.base, tc.o); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := r.m.Configure("/media/", map[string]string{" TV ": "/x/y/"}); err != nil {
		t.Fatal(err)
	}
	s := r.m.Settings()
	if s.Base != "/media" || s.Overrides["TV"] != "/x/y" {
		t.Errorf("stored %+v", s)
	}
	for _, p := range []string{"/media", "/x/y"} {
		if !slices.Contains(r.client.Protected(), p) {
			t.Errorf("%s is not protected", p)
		}
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("timed out waiting")
}

func TestRenameFailureRestoresTheDirectoryOfAMultiFileTorrent(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "Pack", "TV", dl, true)
	r.fake.FS.SetMvHook(func(fs *fake.FS, src, dst string) bool {
		fs.WriteFile(dst+"/x", 1)
		return false
	})
	r.finished("H1")
	if got := r.tor("H1"); got.Directory != dl+"/Pack" || got.BasePath != dl+"/Pack" {
		t.Fatalf("directory %q base %q: it must go back to the folder it was in, not into itself", got.Directory, got.BasePath)
	}
	if !r.fake.FS.Exists(dl + "/Pack/sub/ep2.mkv") {
		t.Error("source lost")
	}
}
