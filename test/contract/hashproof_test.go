//go:build contract

package contract

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

// A proof that does not depend on sampling or on timing. test/contract/rtorrent.rc
// logs a line to /home/rt/hash.log when rtorrent queues a hash check
// (event.download.hash_queued) and when it finishes one (hash_done), with
// d.hashing at the time of the queueing. The watcher can step over a short
// check; this log cannot.
//
// rtorrent hashes for a reason, and d.hashing says which: 1 is the initial
// check every started torrent goes through, 3 is a rehash, which ignores the
// resume data and reads every byte. What is measured is which of the two was
// requested (rehashRequested), not what rtorrent read. The initial check uses
// the resume data, and so reads nothing, only for files whose size and mtime
// still match it; it hashes every other file. So the proof also requires each
// data file's size and mtime to be unchanged by the move (statChanges), checks
// the move's CPU against a Recheck of the same data where the data is big
// enough to tell (TestMoverSameDiskBigData), and TestMtimeChangeIsSeen shows
// both detectors flag a start after one file's mtime was changed.
// d.chunks_hashed does not tell the two kinds apart (0 at queueing and the
// whole torrent at the end, for both). A move leaves a type 1 check and an
// explicit Recheck a type 3, on both versions (see the report), and the same
// function is run on a Recheck of the torrent just moved as its positive
// control.

type hashEvent struct {
	hash   string
	dur    time.Duration // queued to done; -1 if it never finished
	queued string        // the raw hash_queued line
	done   string        // the raw hash_done line
}

func (b *box) hashLog(t testing.TB) []string {
	t.Helper()
	out := strings.TrimSpace(b.sh(t, `cat /home/rt/hash.log 2>/dev/null; true`))
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func logSeconds(t testing.TB, line string) float64 {
	t.Helper()
	i := strings.LastIndex(line, "at=")
	if i < 0 {
		t.Fatalf("no time in hash.log line %q", line)
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(line[i+3:]), 64)
	if err != nil {
		t.Fatalf("cannot read the time in hash.log line %q", line)
	}
	return f
}

// hashEvents pairs the queued and done lines for hash in lines.
func hashEvents(t testing.TB, lines []string, hash string) []hashEvent {
	t.Helper()
	var evs []hashEvent
	var queued float64
	var qline string
	open := false
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 2 || f[1] != hash {
			continue
		}
		switch f[0] {
		case "queued":
			if open {
				evs = append(evs, hashEvent{hash: hash, dur: -1, queued: qline})
			}
			queued, qline, open = logSeconds(t, l), l, true
		case "done":
			if open {
				evs = append(evs, hashEvent{hash, time.Duration((logSeconds(t, l) - queued) * float64(time.Second)), qline, l})
				open = false
			}
		}
	}
	if open {
		evs = append(evs, hashEvent{hash: hash, dur: -1, queued: qline})
	}
	return evs
}

// cpuMs is the CPU time rtorrent (PID 1 of the container) has used, in ms,
// summed over its threads.
func cpuMs(t testing.TB, b *box) int {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSpace(b.sh(t, `cat /proc/1/task/*/schedstat | awk '{s+=$1} END {printf "%d", s/1000000}'`)))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// rehashRequested reports whether any of the events is a rehash: a check
// queued with d.hashing other than 1, the initial check. It says nothing about
// how much the initial check read; see statChanges for that.
func rehashRequested(t testing.TB, evs []hashEvent) bool {
	t.Helper()
	for _, e := range evs {
		if e.dur < 0 {
			t.Errorf("a hash check was queued and had not finished: %s", e.queued)
			return true
		}
		kind := hashKind(t, e.queued)
		if kind != "1" {
			return true
		}
	}
	return false
}

// hashKind is the d.hashing value logged at hash_queued.
func hashKind(t testing.TB, queuedLine string) string {
	t.Helper()
	for _, f := range strings.Fields(queuedLine) {
		if v, ok := strings.CutPrefix(f, "hashing="); ok {
			return v
		}
	}
	t.Fatalf("no hashing= in hash.log line %q", queuedLine)
	return ""
}

// fileStat is a data file's size and mtime as stat prints them (%s and
// %.9Y: seconds with nanoseconds, so a copy that kept only whole seconds is
// caught too).
type fileStat struct{ size, mtime string }

// fileStats lists the files under p (or p itself, a file) by their path
// relative to p ("" for p itself).
func (b *box) fileStats(t testing.TB, p string) map[string]fileStat {
	t.Helper()
	out := b.sh(t, `find "$1" -type f -exec stat --printf '%s\t%.9Y\t%n\n' {} +`, p)
	m := map[string]fileStat{}
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			t.Fatalf("stat printed %q under %s", l, p)
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(f[2], p), "/")
		m[rel] = fileStat{size: f[0], mtime: f[1]}
	}
	if len(m) == 0 {
		t.Fatalf("no data files under %s", p)
	}
	return m
}

// statChanges describes every data file that is missing, new, or has another
// size or mtime in after than in before. Empty means unchanged.
func statChanges(before, after map[string]fileStat) []string {
	var ch []string
	for rel, x := range before {
		y, ok := after[rel]
		switch {
		case !ok:
			ch = append(ch, fmt.Sprintf("%q is missing", rel))
		case x.size != y.size:
			ch = append(ch, fmt.Sprintf("%q size %s -> %s", rel, x.size, y.size))
		case x.mtime != y.mtime:
			ch = append(ch, fmt.Sprintf("%q mtime %s -> %s", rel, x.mtime, y.mtime))
		}
	}
	for rel := range after {
		if _, ok := before[rel]; !ok {
			ch = append(ch, fmt.Sprintf("%q is new", rel))
		}
	}
	sort.Strings(ch)
	return ch
}

// dataStats are the stats of a torrent's data where rtorrent says it is.
func (b *box) dataStats(t testing.TB, hash string) map[string]fileStat {
	t.Helper()
	x, ok := b.find(t, hash)
	if !ok {
		t.Fatalf("torrent %s is not listed", hash)
	}
	return b.fileStats(t, x.DataPath())
}

// hashProof brackets one move.
type hashProof struct {
	b     *box
	hash  string
	lines int
	cpu   int
	stats map[string]fileStat
}

// proofCost is rtorrent's CPU time, in ms, for the move and for the control
// Recheck of the same torrent after it.
type proofCost struct{ move, recheck int }

func (b *box) beginProof(t testing.TB, hash string) hashProof {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	st := b.dataStats(t, hash)
	return hashProof{b: b, hash: hash, lines: len(b.hashLog(t)), cpu: cpuMs(t, b), stats: st}
}

// end asserts that no rehash was requested during the move and that every data
// file kept its size and mtime (so the initial check had nothing to re-read),
// then proves the rehash assertion can see one: it runs a Recheck of the same
// torrent, which is now moved and the same size, and requires rehashRequested
// to say yes. It returns the CPU of both, for the tests that can compare them.
func (p hashProof) end(t testing.TB, size int64) proofCost {
	t.Helper()
	time.Sleep(300 * time.Millisecond) // a check queued late would show here
	cost := cpuMs(t, p.b) - p.cpu
	lines := p.b.hashLog(t)
	evs := hashEvents(t, lines[p.lines:], p.hash)
	for _, e := range evs {
		t.Logf("after the move: %s | %s", e.queued, e.done)
	}
	t.Logf("hash proof: %d hash event(s) after the move, kinds %v, passes %v, rtorrent CPU %d ms", len(evs), kinds(t, evs), durations(evs), cost)
	if rehashRequested(t, evs) {
		t.Errorf("a rehash was requested during the move of %d MiB", size>>20)
	}
	after := p.b.dataStats(t, p.hash)
	for _, c := range statChanges(p.stats, after) {
		t.Errorf("the move changed a data file: %s", c)
	}
	t.Logf("sizes and mtimes kept for %d file(s), e.g. %v", len(after), anyStat(after))

	// Positive control, same assertion code, same torrent.
	n, c0 := len(lines), cpuMs(t, p.b)
	if err := p.b.c.Recheck(t.Context(), p.hash); err != nil {
		t.Fatalf("the positive control's Recheck: %v", err)
	}
	p.b.waitFor(t, p.hash, "the control Recheck to finish", func(x client.Torrent) bool { return !x.Hashing && x.Complete })
	time.Sleep(300 * time.Millisecond)
	ctl := hashEvents(t, p.b.hashLog(t)[n:], p.hash)
	for _, e := range ctl {
		t.Logf("control Recheck: %s | %s", e.queued, e.done)
	}
	rc := cpuMs(t, p.b) - c0
	t.Logf("positive control: Recheck of the same %d MiB left %d event(s), kinds %v, passes %v, rtorrent CPU %d ms",
		size>>20, len(ctl), kinds(t, ctl), durations(ctl), rc)
	if len(ctl) == 0 || !rehashRequested(t, ctl) {
		t.Errorf("the assertion did not see a Recheck of the same torrent as a rehash: %v", ctl)
	}
	return proofCost{move: cost, recheck: rc}
}

func anyStat(m map[string]fileStat) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return fmt.Sprintf("%q size %s mtime %s", keys[0], m[keys[0]].size, m[keys[0]].mtime)
}

func kinds(t testing.TB, evs []hashEvent) []string {
	t.Helper()
	var k []string
	for _, e := range evs {
		k = append(k, hashKind(t, e.queued))
	}
	return k
}

func durations(evs []hashEvent) []time.Duration {
	var d []time.Duration
	for _, e := range evs {
		d = append(d, e.dur.Round(time.Millisecond))
	}
	return d
}
