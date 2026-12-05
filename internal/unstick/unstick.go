// Package unstick restarts a hash check that rtorrent queued and never ran.
//
// rtorrent checks a new torrent before it starts it. Now and then, when many
// are loaded together, a check stays queued for good: no piece is read, no
// file is made, and the torrent sits at "Checking 0%" (two of 34 did on
// 2026-11-27). Taking the check out of the queue and putting it back clears
// it. A check that is only waiting its turn behind one that is running is
// left alone.
//
// Stuck checks are restarted one at a time. Put back together, they stick
// together again: of seven restarted in the same instant on 2026-12-05, five
// were still queued after three goes, and each ran when restarted alone.
package unstick

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
)

// RT is the part of the rtorrent client the watcher uses.
type RT interface {
	CheckState(ctx context.Context, hash string) (client.CheckState, error)
	RestartCheck(ctx context.Context, hash string) error
	Start(ctx context.Context, hash string) error
}

const (
	// Wait is how long a check must sit queued, with nothing checking anywhere, before it is restarted.
	// rtorrent starts the next check in its queue at once, so a queue that has stood still this long is
	// stuck; at three minutes a person saw "Checking 0%" for over five (2026-11-28). Restarting one that
	// was about to run costs nothing: it goes back in the queue.
	Wait = 30 * time.Second
	// Every is how often Run looks: often enough to see a queue stand still for Wait three times over.
	Every = 10 * time.Second
	// MaxTries is how often one torrent's check is restarted before it is left for a person.
	MaxTries = 3
)

// seen is a queued check that has not moved.
type seen struct {
	since  time.Time
	hashed int64
}

// Stuck is a check the watcher restarted MaxTries times and that still sits
// queued: it is left for a person.
type Stuck struct {
	Hash  string
	Since int64 // Unix time the watcher gave up
}

// Watcher finds stuck checks and restarts them.
type Watcher struct {
	RT   RT
	List func() []client.Torrent
	Log  *slog.Logger
	Now  func() time.Time

	waiting map[string]seen // queued, not running, by hash
	restart map[string]bool // restarted by us: hash -> start it when the check is done
	tries   map[string]int
	last    string    // the check restarted most recently
	lastAt  time.Time // and when

	// The maps above belong to the goroutine that calls Tick. These are also
	// read and written by GivenUp and Retry, and mu is never held across a
	// call to rtorrent, which can take a long time to answer.
	mu     sync.Mutex
	gaveUp map[string]int64 // hash -> Unix time
	asked  map[string]bool  // a person asked for another go
	kick   chan struct{}
}

// GivenUp lists the checks left for a person, oldest first.
func (w *Watcher) GivenUp() []Stuck {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Stuck, 0, len(w.gaveUp))
	for h, at := range w.gaveUp {
		out = append(out, Stuck{Hash: h, Since: at})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Since != out[j].Since {
			return out[i].Since < out[j].Since
		}
		return out[i].Hash < out[j].Hash
	})
	return out
}

// Retry gives a check the watcher gave up on a fresh set of tries, starting
// with one at the next look, which it asks for now. It reports false for a
// torrent the watcher has not given up on.
func (w *Watcher) Retry(hash string) bool {
	w.mu.Lock()
	_, ok := w.gaveUp[hash]
	if ok {
		delete(w.gaveUp, hash)
		if w.asked == nil {
			w.asked = map[string]bool{}
		}
		w.asked[hash] = true
	}
	kick := w.kicks()
	w.mu.Unlock()
	if ok {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	return ok
}

// kicks is the channel Retry wakes Run through. mu must be held.
func (w *Watcher) kicks() chan struct{} {
	if w.kick == nil {
		w.kick = make(chan struct{}, 1)
	}
	return w.kick
}

// Run looks every interval until ctx ends.
func (w *Watcher) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	w.mu.Lock()
	kick := w.kicks()
	w.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
		w.Tick(ctx)
	}
}

// Tick is one look at the torrents.
func (w *Watcher) Tick(ctx context.Context) {
	if w.waiting == nil {
		w.waiting, w.restart, w.tries = map[string]seen{}, map[string]bool{}, map[string]int{}
	}
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	list := w.List()
	names := make(map[string]string, len(list))
	hashing := map[string]bool{}
	for _, t := range list {
		names[t.Hash] = t.Name
		if t.Hashing && t.Status != client.StatusMoving {
			hashing[t.Hash] = true
		}
	}

	// A check we restarted that is done: start the torrent if it was meant to run and is not running.
	for h, start := range w.restart {
		if hashing[h] {
			continue
		}
		delete(w.restart, h)
		if _, there := names[h]; !there || !start {
			continue
		}
		// The restart starts a torrent that was started, so this is only for one that did not take.
		if s, err := w.RT.CheckState(ctx, h); err == nil && s.Started {
			continue
		}
		if err := w.RT.Start(ctx, h); err != nil {
			w.Log.Warn("unstick: could not start a torrent after its check", "name", names[h], "error", err)
			continue
		}
		w.Log.Info("unstick: started a torrent after its restarted check", "name", names[h])
	}

	states := make(map[string]client.CheckState, len(hashing))
	running := false
	for h := range hashing {
		s, err := w.RT.CheckState(ctx, h)
		if err != nil {
			// Not knowing whether a check is running, nothing is restarted this time.
			w.Log.Warn("unstick: could not read a check's state", "name", names[h], "error", err)
			return
		}
		states[h] = s
		running = running || s.Running
	}
	for h := range w.waiting {
		if s, ok := states[h]; !ok || !s.Queued || s.Running {
			delete(w.waiting, h)
		}
	}
	for h := range w.tries {
		if _, there := names[h]; !there {
			delete(w.tries, h)
		}
	}
	stuck := func(h string) bool {
		s, ok := states[h]
		return ok && s.Queued && !s.Running
	}
	w.mu.Lock()
	asked := w.asked
	w.asked = nil
	for h := range w.gaveUp {
		if !stuck(h) {
			delete(w.gaveUp, h) // it ran, finished or was removed
		}
	}
	w.mu.Unlock()
	// A person asked: fresh tries, and one is restarted now, whatever the queue
	// is doing. Any others asked for in the same look follow one at a time.
	first := ""
	for h := range asked {
		if !stuck(h) {
			continue
		}
		w.tries[h] = 0
		w.waiting[h] = seen{since: now.Add(-Wait), hashed: states[h].Hashed}
		if first == "" || h < first {
			first = h
		}
	}
	if first != "" {
		delete(w.waiting, first)
		w.again(ctx, first, states[first], names[first])
		w.last, w.lastAt = first, now
		return
	}
	if running {
		// The queue is moving: everything queued is waiting its turn.
		clear(w.waiting)
		return
	}
	// The one restarted last gets Wait to run before another is put beside it.
	if w.last != "" && stuck(w.last) && now.Sub(w.lastAt) < Wait {
		for h, s := range states {
			if _, ok := w.waiting[h]; s.Queued && !ok {
				w.waiting[h] = seen{since: now, hashed: s.Hashed}
			}
		}
		return
	}
	next := ""
	for h, s := range states {
		if !s.Queued {
			continue
		}
		was, ok := w.waiting[h]
		if !ok || was.hashed != s.Hashed {
			w.waiting[h] = seen{since: now, hashed: s.Hashed}
			continue
		}
		if now.Sub(was.since) < Wait {
			continue
		}
		if w.tries[h] >= MaxTries {
			delete(w.waiting, h)
			w.mu.Lock()
			if w.gaveUp == nil {
				w.gaveUp = map[string]int64{}
			}
			if _, already := w.gaveUp[h]; !already {
				w.gaveUp[h] = now.Unix()
				w.Log.Warn("unstick: gave up on a hash check that stays queued", "name", names[h], "tries", w.tries[h])
			}
			w.mu.Unlock()
			continue
		}
		// One a look: the one tried least, so none is passed over for good.
		if next == "" || w.tries[h] < w.tries[next] || (w.tries[h] == w.tries[next] && h < next) {
			next = h
		}
	}
	if next != "" {
		delete(w.waiting, next)
		w.again(ctx, next, states[next], names[next])
		w.last, w.lastAt = next, now
	}
}

// again takes one stuck check out of rtorrent's queue and puts it back.
func (w *Watcher) again(ctx context.Context, h string, s client.CheckState, name string) {
	w.tries[h]++
	if err := w.RT.RestartCheck(ctx, h); err != nil {
		w.Log.Warn("unstick: could not restart a stuck check", "name", name, "error", err)
		return
	}
	// A torrent restarted earlier and stuck again keeps what it was meant to do.
	w.restart[h] = s.Started || w.restart[h]
	w.Log.Info("unstick: restarted a hash check that was queued and never ran", "name", name, "try", w.tries[h], "pieces_read", s.Hashed)
}
