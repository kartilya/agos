//go:build contract

package contract

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

// The tracker every test torrent names. Nothing listens on port 1, so the
// connection is refused at once and no packet leaves the container. 0.15.5
// silently drops a torrent with no tracker at all, so a torrent needs one.
const deadTracker = "http://127.0.0.1:1/announce"

const dlDir = "/data/dl"

// newPayload makes data for a single-file or a multi-file torrent of about
// size bytes, different from every other payload's.
func (b *box) newPayload(multi bool, size int) payload {
	n := b.unique()
	seed := uint64(n)*7919 + 17
	if !multi {
		name := fmt.Sprintf("single-%d.bin", n)
		return payload{name: name, files: []pfile{{name, randBytes(seed, size)}}}
	}
	return payload{
		name: fmt.Sprintf("multi-%d", n), multi: true,
		files: []pfile{
			{"a.bin", randBytes(seed, size*3/5)},
			{"sub dir/b.bin", randBytes(seed+1, size*2/5)},
		},
	}
}

// torrentAdded is a torrent loaded into rtorrent by a test.
type torrentAdded struct {
	hash string
	p    payload
}

// add deploys p's data into dlDir and loads it, started, with the label. It
// waits until the torrent is complete and active, and removes the torrent and
// its data when the test ends, wherever it has been moved to.
func (b *box) add(t testing.TB, p payload, label string) torrentAdded {
	t.Helper()
	file, hash := p.torrent(deadTracker)
	b.deploy(t, p, dlDir)
	b.cleanupTorrent(t, hash, p.name)
	if err := b.c.LoadRaw(t.Context(), file, true, label); err != nil {
		t.Fatalf("LoadRaw: %v", err)
	}
	b.waitFor(t, hash, "complete and active", func(x client.Torrent) bool { return x.Complete && x.Active && !x.Hashing })
	return torrentAdded{hash, p}
}

func (b *box) cleanupTorrent(t testing.TB, hash, name string) {
	t.Cleanup(func() {
		b.callErr("d.erase", hash)
		// The data may be anywhere a test moved it; every test keeps its
		// data under /data, /bind-b and /scratch2.
		b.exec(nil, false, "sh", "-c", `find /data /bind-b /scratch2 -name "$1" -prune -exec rm -rf {} + 2>/dev/null; true`, "sh", name)
	})
}

// sample is what the watcher saw of a torrent at one moment.
type sample struct {
	at                              time.Duration
	hashing, open, active, complete int64
	done                            int64
	bad                             string // set when the call or its answer was not what was asked for
}

// watcher polls a torrent to see whether a hash check ran during a sequence
// of calls. Each sample is ONE d.multicall2 round trip that reads all five
// fields, so the samples are a few milliseconds apart (the measured gaps are
// logged by noHashCheck). rtorrent hashes in its own time, so a check of a big
// enough torrent is seen as d.hashing = 1 in several consecutive samples.
type watcher struct {
	b       *box
	hash    string
	quit    chan struct{}
	wg      sync.WaitGroup
	mu      sync.Mutex
	samples []sample
}

var watchFields = []string{"d.hash=", "d.hashing=", "d.is_open=", "d.is_active=", "d.complete=", "d.completed_bytes="}

func (b *box) watch(hash string) *watcher {
	w := &watcher{b: b, hash: hash, quit: make(chan struct{})}
	start := time.Now()
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		args := append([]any{"", "main"}, anySlice(watchFields)...)
		for {
			select {
			case <-w.quit:
				return
			default:
			}
			s := sample{at: time.Since(start), hashing: -1, open: -1, active: -1, complete: -1, done: -1}
			res, err := b.callErr("d.multicall2", args...)
			rows, isList := res.([]any)
			switch {
			case err != nil:
				s.bad = err.Error()
			case !isList:
				s.bad = fmt.Sprintf("d.multicall2 answered %T, not a list", res)
			default:
				s.bad = "the torrent was not in the list"
				for _, r := range rows {
					row, _ := r.([]any)
					if len(row) != len(watchFields) || row[0] != hash {
						continue
					}
					var v [5]int64
					s.bad = ""
					for i := range v {
						n, ok := row[i+1].(int64)
						if !ok {
							s.bad = fmt.Sprintf("field %s answered %T, not an integer", watchFields[i+1], row[i+1])
							break
						}
						v[i] = n
					}
					if s.bad == "" {
						s.hashing, s.open, s.active, s.complete, s.done = v[0], v[1], v[2], v[3], v[4]
					}
				}
			}
			w.mu.Lock()
			w.samples = append(w.samples, s)
			w.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	return w
}

func anySlice(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func (w *watcher) stop() []sample {
	close(w.quit)
	w.wg.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]sample(nil), w.samples...)
}

// gaps returns the mean and the largest time between consecutive samples.
func gaps(samples []sample) (mean, worst time.Duration) {
	if len(samples) < 2 {
		return 0, 0
	}
	for i := 1; i < len(samples); i++ {
		g := samples[i].at - samples[i-1].at
		mean += g
		worst = max(worst, g)
	}
	return mean / time.Duration(len(samples)-1), worst
}

// noHashCheck fails the test if the samples show rtorrent hashing, or the
// completed bytes of an open torrent dropping below size, and if there are too
// few samples to prove anything.
//
// "Hashing" needs a definition. On 0.15.5 the first sample after d.start
// sometimes reads d.hashing = 1 for a single sample, with the torrent complete
// and every byte counted done: rtorrent passes through its hashing state at
// once, on the fast-resume path, without reading the data. A real check of the
// 64 MiB test data shows d.hashing = 1 in 18 or more consecutive samples (the
// positive control, TestStopStartRecheckErase). So a run of 2 or more
// consecutive samples, or any hashing sample where the torrent is not complete
// with every byte done, is a hash check; a single such blip is logged.
func noHashCheck(t testing.TB, samples []sample, size int64) {
	t.Helper()
	var open, blips int
	for i, s := range samples {
		if s.bad != "" {
			t.Errorf("sample %d at %v is unusable: %s", i, s.at, s.bad)
			continue
		}
		if s.open == 1 {
			open++
			if s.done < size {
				t.Errorf("at %v the completed bytes of an open torrent were %d, below %d", s.at, s.done, size)
			}
		}
		if s.hashing > 0 {
			blips++
			if s.complete != 1 || s.done < size {
				t.Errorf("hashing sample %d with the torrent incomplete: %+v", i, s)
			}
		}
	}
	mean, worst := gaps(samples)
	t.Logf("no hash check: %d samples over %v, %d with the torrent open; gap between samples mean %v, worst %v; %d one-sample hashing blips",
		len(samples), lastAt(samples), open, mean, worst, blips)
	if run := longestHashing(samples); run >= 2 {
		t.Errorf("rtorrent was hashing in %d consecutive samples", run)
	}
	if len(samples) < 20 {
		t.Errorf("only %d samples were taken: the watcher is too slow to prove anything", len(samples))
	}
}

func lastAt(s []sample) time.Duration {
	if len(s) == 0 {
		return 0
	}
	return s[len(s)-1].at
}

func sawHashing(samples []sample) bool { return longestHashing(samples) > 0 }

// longestHashing is the longest run of consecutive samples with d.hashing = 1.
func longestHashing(samples []sample) int {
	best, run := 0, 0
	for _, s := range samples {
		if s.hashing > 0 {
			run++
			best = max(best, run)
		} else {
			run = 0
		}
	}
	return best
}
