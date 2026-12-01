//go:build contract

package contract

import (
	"path"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

// startCost is what one d.start of a closed, complete torrent cost rtorrent.
type startCost struct {
	cpu  int // ms of rtorrent CPU from the start to complete and active
	evs  []hashEvent
	dips int   // watcher samples with the torrent open and fewer bytes done than its size
	min  int64 // the fewest completed bytes the watcher saw while it was open
}

// stopStart closes a torrent, runs between (which may touch its data), starts
// it and waits until it is complete and active again.
func (b *box) stopStart(t *testing.T, hash string, size int64, between func()) startCost {
	t.Helper()
	if err := b.c.Stop(t.Context(), hash); err != nil {
		t.Fatal(err)
	}
	between()
	time.Sleep(300 * time.Millisecond)
	n, c0 := len(b.hashLog(t)), cpuMs(t, b)
	w := b.watch(hash)
	if err := b.c.Start(t.Context(), hash); err != nil {
		w.stop()
		t.Fatal(err)
	}
	b.waitFor(t, hash, "complete and active", func(x client.Torrent) bool { return x.Complete && x.Active && !x.Hashing })
	time.Sleep(300 * time.Millisecond)
	samples := w.stop()
	sc := startCost{cpu: cpuMs(t, b) - c0, evs: hashEvents(t, b.hashLog(t)[n:], hash), min: size}
	for _, s := range samples {
		if s.bad != "" {
			t.Errorf("sample at %v is unusable: %s", s.at, s.bad)
		}
		if s.open == 1 && s.done < size {
			sc.dips++
			sc.min = min(sc.min, s.done)
		}
	}
	return sc
}

// The negative control of the move tests' mtime and CPU detectors. rtorrent's
// initial check trusts its resume data only for files whose mtime and size
// still match it. A move that changed an mtime would therefore make the start
// after it re-read that file while logging only an initial check (d.hashing
// 1), which rehashRequested does not flag. This changes one file's mtime (not
// its contents) of a closed 256 MiB torrent and requires statChanges to report
// exactly that file, and the start to show the read that an unchanged start
// does not.
func TestMtimeChangeIsSeen(t *testing.T) {
	b := theBox
	p := b.newPayload(true, bigSize*4)
	a := b.add(t, p, "")
	size := p.size()
	data := path.Join(dlDir, p.name)
	touched := "sub dir/b.bin"
	touchedSize := int64(len(p.files[1].data))
	if p.files[1].rel != touched {
		t.Fatalf("the payload's second file is %q", p.files[1].rel)
	}

	// The reference: a start with nothing changed.
	var before map[string]fileStat
	same := b.stopStart(t, a.hash, size, func() { before = b.fileStats(t, data) })
	if ch := statChanges(before, b.fileStats(t, data)); len(ch) != 0 {
		t.Fatalf("a stop and start changed the data: %v", ch)
	}

	// One file's mtime moved to 2001, contents untouched.
	var ch []string
	changed := b.stopStart(t, a.hash, size, func() {
		before = b.fileStats(t, data)
		b.sh(t, `touch -m -d "2001-02-03 04:05:06.123456789" "$1"`, path.Join(data, touched))
		ch = statChanges(before, b.fileStats(t, data))
	})
	t.Logf("statChanges after the touch: %v", ch)
	if len(ch) != 1 || !strings.HasPrefix(ch[0], `"`+touched+`" mtime `) {
		t.Errorf("statChanges reported %v, want exactly the mtime of %q", ch, touched)
	}

	// The full read, for scale.
	n, c0 := len(b.hashLog(t)), cpuMs(t, b)
	if err := b.c.Recheck(t.Context(), a.hash); err != nil {
		t.Fatal(err)
	}
	b.waitFor(t, a.hash, "the Recheck to finish", func(x client.Torrent) bool { return !x.Hashing && x.Complete })
	time.Sleep(300 * time.Millisecond)
	full := startCost{cpu: cpuMs(t, b) - c0, evs: hashEvents(t, b.hashLog(t)[n:], a.hash)}

	for _, c := range []struct {
		name string
		c    startCost
	}{{"unchanged start", same}, {"start after the touch", changed}, {"Recheck", full}} {
		for _, e := range c.c.evs {
			t.Logf("%s: %s | %s", c.name, e.queued, e.done)
		}
		t.Logf("%s: rtorrent CPU %d ms, %d hash event(s), kinds %v, passes %v, %d samples open below full size, fewest bytes done %d",
			c.name, c.c.cpu, len(c.c.evs), kinds(t, c.c.evs), durations(c.c.evs), c.c.dips, c.c.min)
	}
	// The chunks that hold any byte of the touched file: from the one its first
	// byte is in to the last.
	firstChunk := (size - touchedSize) / pieceLen
	untouched := firstChunk * pieceLen
	t.Logf("touched %q: %d of %d bytes; the chunks it overlaps hold %d bytes, the others %d", touched, touchedSize, size, size-untouched, untouched)

	// The unchanged start reads nothing.
	if same.dips != 0 || len(same.evs) != 1 || rehashRequested(t, same.evs) {
		t.Errorf("the unchanged start: %d samples below full size, events %v", same.dips, same.evs)
	}
	// After the touch rtorrent still logs only an initial check, so
	// rehashRequested cannot see this; that is why the move tests check the
	// mtimes.
	if len(changed.evs) != 1 || rehashRequested(t, changed.evs) {
		t.Errorf("the start after the touch left %v, want one initial check", changed.evs)
	}
	// It re-reads the touched file and only it: the completed bytes drop by
	// more than half of the file (the watcher can miss the lowest point while
	// the hashing refills them), and never below the chunks of the other file.
	if changed.min > size-touchedSize/2 || changed.min < untouched {
		t.Errorf("after the touch the fewest completed bytes seen were %d; want from %d (only the touched file's chunks undone) to %d", changed.min, untouched, size-touchedSize/2)
	}
	// And the read shows in the CPU, as a move's would.
	t.Logf("CPU: unchanged start %d ms, start after the touch %d ms, Recheck %d ms", same.cpu, changed.cpu, full.cpu)
	// The completed-bytes dip above is the proof; CPU on a shared runner is
	// noisy (92 ms against 31 ms failed "three times" once).
	if changed.cpu < 2*same.cpu {
		t.Errorf("the start after the touch cost %d ms of rtorrent CPU, under twice the unchanged start's %d ms", changed.cpu, same.cpu)
	}
}
