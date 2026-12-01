// Package queue is the one serial queue every change a user asks for goes
// through (start, stop, label, remove, add, move). Enqueue returns at once, so
// a click never waits on rtorrent; the action runs when rtorrent answers.
//
// The queue lives in memory only: a restart drops whatever was waiting. That
// is acceptable for this plan.
package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
)

// Action states.
const (
	StatePending = "pending"
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

const (
	retryLimit = 10 * time.Minute
	// A request can queue 5,000 actions at once, each announcing itself, so a
	// reader that is merely a little slow must not be dropped. A subscriber
	// that still falls this far behind is closed.
	subscriberBuf = 16384
	keepFinished  = 256
	steadyBackoff = 10 * time.Second
)

var backoffs = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second}

// Clock lets tests move time by hand.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// RealClock is the wall clock.
type RealClock struct{}

func (RealClock) Now() time.Time                         { return time.Now() }
func (RealClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Action is one change to make. Label is a short human description, such as
// "Stop Show.S01", shown in the interface's pending list.
type Action struct {
	Kind  string
	Hash  string
	Label string
	Do    func(ctx context.Context) error
}

// Update is the state of one action.
type Update struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Hash     string `json:"hash"`
	Label    string `json:"label"`
	State    string `json:"state"`
	Error    string `json:"error"`
	Attempts int    `json:"attempts"`
	At       int64  `json:"at"` // unix seconds of the state change
}

type item struct {
	action Action
	upd    Update
	first  time.Time // first attempt
	done   chan struct{}
}

// Queue runs actions one at a time, in order.
type Queue struct {
	clock Clock

	mu        sync.Mutex
	items     []*item          // pending or running, in order
	byID      map[string]*item // items plus recently finished ones
	finished  []string         // finished ids, oldest first
	next      int64
	subs      map[int]chan Update
	nextSubID int
	wake      chan struct{}
	onDone    []func(Update)
	// waitingMessage and giveUpMessage say which client the queue waits for.
	waitingMessage string
	giveUpMessage  string
}

// Option changes how a queue is made.
type Option func(*Queue)

// WithClientName names the torrent client in the notes an action shows while
// it waits and when it gives up. Without it the client is rtorrent.
func WithClientName(name string) Option {
	return func(q *Queue) {
		q.waitingMessage = "waiting for " + name
		q.giveUpMessage = name + " didn't answer"
	}
}

// New returns an idle queue; nothing runs until Run.
func New(clock Clock, opts ...Option) *Queue {
	q := &Queue{
		clock: clock,
		byID:  map[string]*item{},
		subs:  map[int]chan Update{},
		wake:  make(chan struct{}, 1),
	}
	WithClientName("rtorrent")(q)
	for _, o := range opts {
		o(q)
	}
	return q
}

// OnDone registers fn to be called for each action that succeeds, on the
// queue's goroutine, just before the action is reported done: whoever waits
// on it sees what fn did. Register before Run; fn must not block.
func (q *Queue) OnDone(fn func(Update)) { q.onDone = append(q.onDone, fn) }

// succeeded runs the OnDone callbacks, then marks it done.
func (q *Queue) succeeded(it *item, note string) {
	q.mu.Lock()
	u := it.upd
	q.mu.Unlock()
	u.State, u.Error = StateDone, note
	for _, fn := range q.onDone {
		fn(u)
	}
	q.set(it, StateDone, note)
}

// Enqueue adds an action and returns its id. It never blocks.
func (q *Queue) Enqueue(a Action) string {
	q.mu.Lock()
	q.next++
	it := &item{action: a, done: make(chan struct{})}
	it.upd = Update{
		ID: fmt.Sprintf("a%06d", q.next), Kind: a.Kind, Hash: a.Hash, Label: a.Label,
		State: StatePending, At: q.clock.Now().Unix(),
	}
	q.items = append(q.items, it)
	q.byID[it.upd.ID] = it
	q.emit(it.upd)
	id := it.upd.ID
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return id
}

// emit sends to every subscriber, dropping any that would block. Callers hold q.mu.
func (q *Queue) emit(u Update) {
	for id, ch := range q.subs {
		select {
		case ch <- u:
		default:
			delete(q.subs, id)
			close(ch)
		}
	}
}

// Subscribe returns a channel of updates and an idempotent cancel func. A
// subscriber that falls behind has its channel closed and must subscribe again.
func (q *Queue) Subscribe() (<-chan Update, func()) {
	ch := make(chan Update, subscriberBuf)
	q.mu.Lock()
	id := q.nextSubID
	q.nextSubID++
	q.subs[id] = ch
	q.mu.Unlock()
	cancel := func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if c, ok := q.subs[id]; ok {
			delete(q.subs, id)
			close(c)
		}
	}
	return ch, cancel
}

// Pending returns every action that is pending or running, in order.
func (q *Queue) Pending() []Update {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Update, 0, len(q.items))
	for _, it := range q.items {
		out = append(out, it.upd)
	}
	return out
}

// Wait blocks until the action is done or failed. An id that is unknown, or
// finished long enough ago to be forgotten, is an error.
func (q *Queue) Wait(ctx context.Context, id string) (Update, error) {
	q.mu.Lock()
	it, ok := q.byID[id]
	q.mu.Unlock()
	if !ok {
		return Update{}, fmt.Errorf("queue: unknown action %q", id)
	}
	select {
	case <-it.done:
		q.mu.Lock()
		defer q.mu.Unlock()
		return it.upd, nil
	case <-ctx.Done():
		return Update{}, ctx.Err()
	}
}

// set records a state change and tells subscribers.
func (q *Queue) set(it *item, state, errMsg string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	it.upd.State = state
	it.upd.Error = errMsg
	it.upd.At = q.clock.Now().Unix()
	if state == StateDone || state == StateFailed {
		q.items = q.items[1:]
		q.finished = append(q.finished, it.upd.ID)
		if len(q.finished) > keepFinished {
			delete(q.byID, q.finished[0])
			q.finished = q.finished[1:]
		}
		close(it.done)
	}
	q.emit(it.upd)
}

func (q *Queue) head() *item {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil
	}
	return q.items[0]
}

// Run executes actions until ctx is cancelled. Actions still queued then stay
// pending.
func (q *Queue) Run(ctx context.Context) {
	for {
		it := q.head()
		if it == nil {
			select {
			case <-q.wake:
				continue
			case <-ctx.Done():
				return
			}
		}
		if !q.process(ctx, it) {
			return
		}
	}
}

// process runs one action to a final state. It reports false if ctx ended first.
func (q *Queue) process(ctx context.Context, it *item) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		if it.first.IsZero() {
			it.first = q.clock.Now()
		}
		q.mu.Lock()
		it.upd.Attempts++
		attempts := it.upd.Attempts
		q.mu.Unlock()
		q.set(it, StateRunning, "")

		err := safeDo(ctx, it.action.Do)
		if err == nil {
			// The work is done, whatever became of the context meanwhile;
			// putting it back to pending would run it a second time.
			q.succeeded(it, "")
			return true
		}
		var note interface{ DoneNote() string }
		if errors.As(err, &note) {
			// Nothing was wrong and nothing was left to do: done, with a plain
			// line saying why.
			q.succeeded(it, note.DoneNote())
			return true
		}
		if ctx.Err() != nil {
			q.set(it, StatePending, "")
			return false
		}
		switch {
		case !errors.Is(err, client.ErrUnavailable):
			q.set(it, StateFailed, errorText(err))
			return true
		case q.clock.Now().Sub(it.first) >= retryLimit:
			msg := q.giveUpMessage
			var g interface{ GiveUpMessage() string }
			if errors.As(err, &g) {
				msg = g.GiveUpMessage() // the action knows what the user needs to be told
			}
			q.set(it, StateFailed, msg)
			return true
		}
		q.set(it, StatePending, q.waitingMessage)
		wait := steadyBackoff
		if attempts-1 < len(backoffs) {
			wait = backoffs[attempts-1]
		}
		select {
		case <-q.clock.After(wait):
		case <-ctx.Done():
			return false
		}
	}
}

func safeDo(ctx context.Context, do func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("action panicked: %v", r)
		}
	}()
	return do(ctx)
}

func errorText(err error) string {
	var u client.UserText
	if errors.As(err, &u) {
		return u.UserText()
	}
	return err.Error()
}
