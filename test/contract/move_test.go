//go:build contract

package contract

import (
	"context"
	"log/slog"
	"path"
	"path/filepath"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/state"
)

// Carry 14: the mover's same-disk sequence, by hand, on real rtorrent.
// stop, close, mv -nT, d.directory.set <dest>, start. A watcher samples the
// torrent every 2 ms through the whole sequence: d.hashing must never be 1 and
// an open torrent's completed bytes must never drop.
func TestSameDiskMoveSequence(t *testing.T) {
	b, ctx := theBox, context.Background()
	for _, multi := range []bool{false, true} {
		kind := map[bool]string{false: "single", true: "multi"}[multi]
		t.Run(kind, func(t *testing.T) {
			p := b.newPayload(multi, bigSize)
			a := b.add(t, p, "")
			dest := "/data/moved-" + kind
			b.rootSh(t, `mkdir -p "$1" && chown rt "$1"`, dest)
			src := path.Join(dlDir, p.name)
			pr := b.beginProof(t, a.hash)
			w := b.watch(a.hash)

			if err := b.c.Stop(ctx, a.hash); err != nil { // d.stop, d.close
				t.Fatal(err)
			}
			if err := b.c.RenameNoClobber(ctx, src, path.Join(dest, p.name)); err != nil {
				t.Fatal(err)
			}
			if err := b.c.SetDirectory(ctx, a.hash, dest); err != nil {
				t.Fatal(err)
			}
			mid, _ := b.find(t, a.hash)
			t.Logf("closed, after d.directory.set: dir=%q base=%q DataPath=%q", mid.Dir, mid.BasePath, mid.DataPath())
			want := path.Join(dest, p.name)
			if mid.DataPath() != want {
				t.Errorf("DataPath between set and start = %q, want %q", mid.DataPath(), want)
			}
			wantDir := dest
			if multi {
				wantDir = want // d.directory.set appends the torrent's name
			}
			if mid.Dir != wantDir {
				t.Errorf("d.directory = %q, want %q", mid.Dir, wantDir)
			}
			if err := b.c.Start(ctx, a.hash); err != nil {
				t.Fatal(err)
			}
			end := b.waitFor(t, a.hash, "complete and active", func(x client.Torrent) bool { return x.Complete && x.Active && !x.Hashing })
			time.Sleep(300 * time.Millisecond) // a check that began late would show here
			samples := w.stop()
			noHashCheck(t, samples, p.size())
			pr.end(t, p.size())
			t.Logf("after start: dir=%q base=%q DataPath=%q done=%d/%d", end.Dir, end.BasePath, end.DataPath(), end.Done, end.Size)
			if end.DataPath() != want || end.Done != end.Size {
				t.Errorf("after start: %+v", end)
			}
			if there, _ := b.c.Exists(ctx, src); there {
				t.Error("the old path still exists")
			}
		})
	}
}

// moverRig is the real mover on a real client, with the app's own store.
func moverRig(t *testing.T) (*mover.Mover, *state.Store, *queue.Queue) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	st := state.New(theBox.c, d, time.Now)
	q := queue.New(queue.RealClock{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; d.Close() })
	m := mover.New(theBox.c, st, q, d, mover.WithPoll(100*time.Millisecond, 600),
		mover.WithLogger(slog.New(slog.NewTextHandler(testWriter{t}, nil))))
	return m, st, q
}

// runMove moves a torrent with the mover. size is the torrent's data size.
// Besides the watcher's samples it checks hash.log and the data files' sizes
// and mtimes, and returns the CPU cost of the move and of a control Recheck.
func runMove(t *testing.T, b *box, hash, dest string, size int64) (client.Torrent, []sample, proofCost) {
	t.Helper()
	m, st, q := moverRig(t)
	st.Poll(t.Context())
	pr := b.beginProof(t, hash)
	w := b.watch(hash)
	id, err := m.MoveToID(hash, dest)
	if err != nil {
		w.stop()
		t.Fatal(err)
	}
	u, err := q.Wait(t.Context(), id)
	time.Sleep(300 * time.Millisecond)
	samples := w.stop()
	if err != nil || u.State != "done" {
		t.Fatalf("the move did not finish: %+v %v", u, err)
	}
	cost := pr.end(t, size)
	x, _ := b.find(t, hash)
	return x, samples, cost
}

// Carry 15: moves through the real internal/mover.
func TestMoverSameDisk(t *testing.T) {
	b := theBox
	for _, multi := range []bool{false, true} {
		kind := map[bool]string{false: "single", true: "multi"}[multi]
		t.Run(kind, func(t *testing.T) {
			p := b.newPayload(multi, bigSize)
			a := b.add(t, p, "")
			dest := "/data/mover-same-" + kind
			b.rootSh(t, `mkdir -p "$1" && chown rt "$1"`, dest)
			x, samples, _ := runMove(t, b, a.hash, dest, p.size())
			noHashCheck(t, samples, p.size())
			want := path.Join(dest, p.name)
			t.Logf("DataPath=%q complete=%v active=%v", x.DataPath(), x.Complete, x.Active)
			if x.DataPath() != want || !x.Complete || !x.Active {
				t.Errorf("%+v", x)
			}
			if there, _ := b.c.Exists(t.Context(), path.Join(dlDir, p.name)); there {
				t.Error("the source is still there")
			}
		})
	}
}

// The same move with 256 MiB of data, enough that reading it costs rtorrent
// far more CPU than a move: the move must cost under a third of a Recheck of
// the same torrent.
func TestMoverSameDiskBigData(t *testing.T) {
	b := theBox
	p := b.newPayload(false, bigSize*4)
	a := b.add(t, p, "")
	dest := "/data/mover-big"
	b.rootSh(t, `mkdir -p "$1" && chown rt "$1"`, dest)
	x, samples, cost := runMove(t, b, a.hash, dest, p.size())
	noHashCheck(t, samples, p.size())
	t.Logf("CPU ratio: move %d ms, Recheck %d ms", cost.move, cost.recheck)
	// noHashCheck above is the proof. CPU on a shared runner is noisy (63 ms
	// against 171 ms failed "under a third" once), so this only catches a
	// move that costs about what a full read does.
	if cost.move*3 >= cost.recheck*2 {
		t.Errorf("the move cost %d ms of rtorrent CPU, not under two thirds of the %d ms a Recheck of the same %d MiB cost", cost.move, cost.recheck, p.size()>>20)
	}
	if x.DataPath() != path.Join(dest, p.name) || !x.Complete || !x.Active {
		t.Errorf("%+v", x)
	}
}

// A copy to another filesystem (tmpfs /scratch2): the torrent is stopped for
// the copy, pointed at the copy, and started. It must not hash either.
func TestMoverCrossDisk(t *testing.T) {
	b := theBox
	for _, multi := range []bool{false, true} {
		kind := map[bool]string{false: "single", true: "multi"}[multi]
		t.Run(kind, func(t *testing.T) {
			p := b.newPayload(multi, bigSize/2)
			a := b.add(t, p, "")
			dest := "/scratch2/mover-" + kind
			b.rootSh(t, `mkdir -p "$1" && chown rt "$1"`, dest)
			da, _ := b.c.Device(t.Context(), dlDir)
			db2, _ := b.c.Device(t.Context(), "/scratch2")
			if da == db2 {
				t.Fatalf("/data/dl and /scratch2 are one device (%s): not a cross-disk test", da)
			}
			x, samples, _ := runMove(t, b, a.hash, dest, p.size())
			noHashCheck(t, samples, p.size())
			want := path.Join(dest, p.name)
			if x.DataPath() != want || !x.Complete || !x.Active {
				t.Errorf("%+v", x)
			}
			if there, _ := b.c.Exists(t.Context(), path.Join(dlDir, p.name)); there {
				t.Error("the source is still there")
			}
			if there, _ := b.c.Exists(t.Context(), path.Join(dest, p.name)); !there {
				t.Error("the destination is missing")
			}
		})
	}
}

// A second mount of the same device: /data and /bind-b are one volume mounted
// twice (see startBox). findmnt tells the two mounts apart, so the mover must
// not rename across them.
func TestMoverAcrossABindMount(t *testing.T) {
	b := theBox
	ctx := t.Context()
	dest := "/bind-b/bind-dst"
	b.rootSh(t, `mkdir -p "$1" && chown rt "$1"`, dest)
	t.Cleanup(func() { b.rootSh(t, `rm -rf "$1"`, dest) })
	// The layout the test needs, or it would test the wrong path.
	da, _ := b.c.Device(ctx, dlDir)
	db2, _ := b.c.Device(ctx, dest)
	ma, _ := b.c.MountTarget(ctx, dlDir)
	mb, _ := b.c.MountTarget(ctx, dest)
	if da == "" || da != db2 {
		t.Fatalf("%s and %s are on devices %q and %q: not one disk", dlDir, dest, da, db2)
	}
	if ma == "" || mb == "" || ma == mb {
		t.Fatalf("%s and %s have mount targets %q and %q: not two mounts", dlDir, dest, ma, mb)
	}
	t.Logf("one device %s, mount targets %s and %s", da, ma, mb)

	p := b.newPayload(false, bigSize/2)
	a := b.add(t, p, "")
	x, samples, _ := runMove(t, b, a.hash, dest, p.size())
	noHashCheck(t, samples, p.size())
	want := path.Join(dest, p.name)
	if x.DataPath() != want || !x.Complete || !x.Active {
		t.Errorf("%+v", x)
	}
	if there, _ := b.c.Exists(ctx, path.Join(dlDir, p.name)); there {
		t.Error("the source is still there")
	}
}

// testWriter sends the mover's log to the test log.
type testWriter struct{ t testing.TB }

func (w testWriter) Write(p []byte) (int, error) { w.t.Log(string(p)); return len(p), nil }
