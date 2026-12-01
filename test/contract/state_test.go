//go:build contract

package contract

import (
	"context"
	"path"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

// bigSize is big enough that rtorrent takes visibly long to hash it, so a
// hash check shows up in the watcher's samples. rtorrent reads the data from
// the page cache, so this is fast but not instant.
const bigSize = 64 << 20

func (b *box) isOpen(t testing.TB, hash string) bool { return b.integer(t, "d.is_open", hash) == 1 }

func dataPath(p payload, dir string) string { return path.Join(dir, p.name) }

// Carries 9, 10, 12: Stop, Start, Recheck and Erase.
func TestStopStartRecheckErase(t *testing.T) {
	b, ctx := theBox, context.Background()

	t.Run("Stop closes, and Start alone starts a closed torrent", func(t *testing.T) {
		for _, multi := range []bool{false, true} {
			a := b.add(t, b.newPayload(multi, smallSize), "")
			if err := b.c.Stop(ctx, a.hash); err != nil {
				t.Fatal(err)
			}
			x, _ := b.find(t, a.hash)
			t.Logf("multi=%v after Stop: active=%v open=%v complete=%v done=%d", multi, x.Active, b.isOpen(t, a.hash), x.Complete, x.Done)
			if x.Active || b.isOpen(t, a.hash) || !x.Complete {
				t.Errorf("after Stop: %+v", x)
			}
			if err := b.c.Start(ctx, a.hash); err != nil {
				t.Fatal(err)
			}
			b.waitFor(t, a.hash, "the torrent to be active again", func(x client.Torrent) bool { return x.Active && x.Complete && !x.Hashing })
		}
	})

	t.Run("d.stop alone", func(t *testing.T) {
		// What d.stop leaves behind without d.close, for the record.
		a := b.add(t, b.newPayload(false, smallSize), "")
		b.call(t, "d.stop", a.hash)
		x, _ := b.find(t, a.hash)
		t.Logf("after d.stop only: active=%v open=%v base=%q", x.Active, b.isOpen(t, a.hash), x.BasePath)
		if x.Active {
			t.Errorf("d.stop left it active")
		}
		b.call(t, "d.close", a.hash)
		b.call(t, "d.start", a.hash)
		b.waitFor(t, a.hash, "active", func(x client.Torrent) bool { return x.Active })
	})

	t.Run("Recheck of an active torrent hashes it and it comes back complete", func(t *testing.T) {
		a := b.add(t, b.newPayload(false, bigSize), "")
		n := len(b.hashLog(t))
		w := b.watch(a.hash)
		if err := b.c.Recheck(ctx, a.hash); err != nil {
			t.Fatal(err)
		}
		x := b.waitFor(t, a.hash, "the recheck to finish", func(x client.Torrent) bool { return !x.Hashing && x.Complete && x.Done == x.Size })
		time.Sleep(200 * time.Millisecond)
		samples := w.stop()
		t.Logf("after Recheck: %+v; %d samples, hashing seen: %v", x, len(samples), sawHashing(samples))
		// The watcher's positive control: a real hash check is seen by it, in
		// at least three consecutive samples, so a check is not a one-sample
		// blip it could have stepped over.
		mean, worst := gaps(samples)
		run := longestHashing(samples)
		t.Logf("positive control: hashing in %d consecutive samples; gap between samples mean %v, worst %v", run, mean, worst)
		if run < 3 {
			t.Errorf("a Recheck of a 64 MiB torrent was seen as hashing in at most %d consecutive samples, want 3: the watcher cannot prove that a move does not hash", run)
		}
		evs := hashEvents(t, b.hashLog(t)[n:], a.hash)
		incomplete := 0
		for _, s := range samples {
			if s.hashing > 0 && (s.complete != 1 || s.done < a.p.size()) {
				incomplete++
			}
		}
		t.Logf("positive control: hash.log has %d event(s) %v, kinds %v, for a 64 MiB Recheck; %d of the hashing samples show the torrent incomplete",
			len(evs), durations(evs), kinds(t, evs), incomplete)
		for _, e := range evs {
			t.Logf("Recheck: %s | %s", e.queued, e.done)
		}
		if len(evs) != 1 || !rehashRequested(t, evs) {
			t.Errorf("a Recheck left %v in hash.log, want one finished full check", evs)
		}
		if incomplete < 3 {
			t.Errorf("only %d hashing samples show the torrent incomplete: hashing samples of a real check should", incomplete)
		}
		x, _ = b.find(t, a.hash)
		t.Logf("active after the recheck: %v", x.Active)
	})

	t.Run("Erase removes the torrent and leaves the data", func(t *testing.T) {
		for _, multi := range []bool{false, true} {
			a := b.add(t, b.newPayload(multi, smallSize), "")
			if err := b.c.Erase(ctx, a.hash); err != nil {
				t.Fatal(err)
			}
			if _, found := b.find(t, a.hash); found {
				t.Error("the torrent is still listed")
			}
			if there, err := b.c.Exists(ctx, dataPath(a.p, dlDir)); err != nil || !there {
				t.Errorf("the data is gone after Erase: %v, %v", there, err)
			}
			if err := b.c.Erase(ctx, a.hash); err == nil {
				t.Error("erasing an erased torrent did not fail")
			}
		}
	})
}

// Carry 11: DataPath must be the real data path in every state.
func TestDataPathInEveryState(t *testing.T) {
	b, ctx := theBox, context.Background()
	for _, multi := range []bool{false, true} {
		kind := map[bool]string{false: "single", true: "multi"}[multi]
		t.Run(kind, func(t *testing.T) {
			// Never opened: loaded without start.
			p := b.newPayload(multi, smallSize)
			file, hash := p.torrent(deadTracker)
			b.deploy(t, p, dlDir)
			b.cleanupTorrent(t, hash, p.name)
			if err := b.c.LoadRaw(ctx, file, false, ""); err != nil {
				t.Fatal(err)
			}
			x := b.waitFor(t, hash, "the torrent", func(client.Torrent) bool { return true })
			_ = x
			want := dataPath(p, dlDir)
			state := func(name string) {
				t.Helper()
				x, _ = b.find(t, hash)
				t.Logf("%-22s dir=%q base=%q open=%v active=%v -> DataPath %q", name, x.Dir, x.BasePath, b.isOpen(t, hash), x.Active, x.DataPath())
				if got := x.DataPath(); got != want {
					t.Errorf("%s: DataPath = %q, want %q", name, got, want)
				}
			}
			state("never opened")
			b.call(t, "d.start", hash)
			b.waitFor(t, hash, "active", func(x client.Torrent) bool { return x.Active && x.Complete })
			state("open and active")
			b.call(t, "d.stop", hash)
			state("d.stop only")
			if err := b.c.Stop(ctx, hash); err != nil {
				t.Fatal(err)
			}
			state("stopped and closed")
		})
	}
}

// Carry 13: d.directory.set on a download that is open.
func TestDirectorySetOnAnOpenDownload(t *testing.T) {
	b := theBox
	for _, multi := range []bool{false, true} {
		a := b.add(t, b.newPayload(multi, smallSize), "")
		before, _ := b.find(t, a.hash)
		_, err := b.callErr("d.directory.set", a.hash, "/data/elsewhere")
		after, _ := b.find(t, a.hash)
		t.Logf("multi=%v d.directory.set on an active download: err=%v; before %q active=%v; after %q active=%v open=%v",
			multi, err, before.Dir, before.Active, after.Dir, after.Active, b.isOpen(t, a.hash))
		// Real rtorrent does not refuse: it closes the download and changes its
		// directory. (A multi-file torrent's own folder goes under the new one.)
		if err != nil {
			t.Errorf("d.directory.set on an open download was refused: %v", err)
		}
		if after.Active || b.isOpen(t, a.hash) {
			t.Errorf("the download is still open or active after the change: %+v", after)
		}
		wantDir := "/data/elsewhere"
		if multi {
			wantDir += "/" + a.p.name
		}
		if after.Dir != wantDir {
			t.Errorf("directory = %q, want %q", after.Dir, wantDir)
		}
		// The download is now closed but still wanted started (d.state 1), so
		// d.start alone does nothing, and d.open + d.start leaves it open but
		// not active. Only the stop that the mover sends first clears that.
		state := b.integer(t, "d.state", a.hash)
		b.call(t, "d.start", a.hash)
		time.Sleep(300 * time.Millisecond)
		stuck, _ := b.find(t, a.hash)
		t.Logf("d.state=%d; 300ms after a bare d.start: active=%v open=%v", state, stuck.Active, b.isOpen(t, a.hash))
		if state != 1 || stuck.Active {
			t.Errorf("expected the download to stay wanted-started and inactive, got state %d active %v", state, stuck.Active)
		}
		b.call(t, "d.stop", a.hash)
		b.call(t, "d.close", a.hash)
		b.call(t, "d.directory.set", a.hash, dlDir)
		b.call(t, "d.start", a.hash)
		b.waitFor(t, a.hash, "active after stop, close, set, start", func(x client.Torrent) bool { return x.Active && x.Complete })
	}
}
