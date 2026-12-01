// Package state keeps an in-memory copy of rtorrent's torrents, so no HTTP
// handler waits on rtorrent. A poller refreshes it; readers take a Snapshot
// and follow changes through Subscribe.
package state

import (
	"context"
	"sort"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
)

// Lister is what the poller asks for the torrent list; *rt.Client satisfies it.
type Lister interface {
	List(ctx context.Context) ([]client.Torrent, error)
}

// Totals summarise the torrent list. A torrent that is checking or moving
// counts under none of the four states.
type Totals struct {
	Count       int   `json:"count"`
	Downloading int   `json:"downloading"`
	Seeding     int   `json:"seeding"`
	Stopped     int   `json:"stopped"`
	Errors      int   `json:"errors"`
	UpRate      int64 `json:"upRate"`
	DownRate    int64 `json:"downRate"`
}

// RateSample is the total speeds, in bytes a second, at one applied poll.
type RateSample struct {
	At   int64
	Down int64
	Up   int64
}

// rateKeep is how far back the speed samples go.
const rateKeep = 30 * time.Minute

// Snapshot is the whole state at revision Rev.
type Snapshot struct {
	Rev      int64            `json:"rev"`
	Torrents []client.Torrent `json:"torrents"`
	RtOK     bool             `json:"rtOK"`
	LastOKAt int64            `json:"lastOKAt"`
	Totals   Totals           `json:"totals"`
	// Reason says why the client is not answering when it is not a plain
	// failure: ReasonSignInRefused. It is empty otherwise, and left out.
	Reason string `json:"reason,omitempty"`
	// Stale holds the torrents an action changed after their list was asked
	// for (Store.Touch): what Torrents says about them may be out of date.
	// It is nil when there are none.
	Stale map[string]bool `json:"-"`
}

// Event is one change. Rev rises by exactly one per event.
type Event struct {
	Rev      int64            `json:"rev"`
	Upsert   []client.Torrent `json:"upsert"`
	Remove   []string         `json:"remove"`
	RtOK     bool             `json:"rtOK"`
	LastOKAt int64            `json:"lastOKAt"`
	Totals   Totals           `json:"totals"`
	Reason   string           `json:"reason,omitempty"`
}

// ReasonSignInRefused is the Reason of a client that refused the user name and
// password. The poller then stops until Resume.
const ReasonSignInRefused = "signin_refused"

const subscriberBuffer = 16

// Store is the in-memory copy of rtorrent's torrents.
type Store struct {
	lister Lister
	db     *db.DB
	clock  func() time.Time

	mu       sync.RWMutex
	torrents map[string]client.Torrent // as rtorrent reports them; no moving override
	moving   map[string]bool
	tracker  map[string]string // hash -> tracker host, once asked for ("" = none)
	relearn  map[string]bool   // trackers changed: ask again
	// lastActive: hash -> when a poll last saw a non-zero speed. Kept in the
	// database (activeDirty and activeGone are what is not saved yet).
	lastActive  map[string]int64
	activeDirty map[string]bool
	activeGone  map[string]bool
	rev         int64
	rtOK        bool
	lastOKAt    int64
	reason      string           // why rtOK is false, when it is not a plain failure
	paused      bool             // the poller waits for Resume
	resumeGen   int              // bumped by every Resume
	asked       int64            // polls begun
	stale       map[string]int64 // hash -> polls begun when an action changed it
	subs        map[int]chan Event
	nextSubID   int
	rates       []RateSample // oldest first, the last rateKeep
	finished    []func(client.Torrent)
	polled      []func(int, func(string) bool)

	// Poller state, guarded by pollMu.
	pollMu sync.Mutex
	// refusedLogged: the sign-in refusal is already in the log, and nothing
	// has changed since. Guarded by mu, since Resume clears it.
	refusedLogged bool
	resumed       chan struct{} // Resume nudges Run to poll at once
	// polledOK: a poll has succeeded since New with a list that was not
	// empty. An empty first answer may be rtorrent still loading its
	// session, so it does not count as the first look at the torrents.
	polledOK       bool
	down           bool // the last poll failed
	suspectStreak  int
	seenIncomplete map[string]bool
	lastPersist    time.Time
	activeLoaded   bool // lastActive was read from the database
}

// New returns an empty store. Nothing is polled until Run or Poll.
func New(lister Lister, d *db.DB, clock func() time.Time) *Store {
	return &Store{
		lister:         lister,
		db:             d,
		clock:          clock,
		torrents:       map[string]client.Torrent{},
		moving:         map[string]bool{},
		tracker:        map[string]string{},
		relearn:        map[string]bool{},
		lastActive:     map[string]int64{},
		activeDirty:    map[string]bool{},
		activeGone:     map[string]bool{},
		subs:           map[int]chan Event{},
		seenIncomplete: map[string]bool{},
		stale:          map[string]int64{},
		resumed:        make(chan struct{}, 1),
	}
}

// Resume lets the poller ask again after it stopped for a refused sign-in.
// Run polls at once. Call it when something has changed that may let the
// client answer: a retry of the sign-in that worked.
func (s *Store) Resume() {
	s.mu.Lock()
	s.paused = false
	s.resumeGen++
	s.refusedLogged = false
	s.mu.Unlock()
	select {
	case s.resumed <- struct{}{}:
	default:
	}
}

// clientName is what the lister calls itself in a log line: rtorrent unless
// it says otherwise.
func clientName(v any) string {
	if n, ok := v.(interface{ Name() string }); ok && n.Name() != "" {
		return n.Name()
	}
	return "rtorrent"
}

// Touch says an action has just changed hash in rtorrent. Until a list asked
// for after now is applied, Snapshot names it in Stale.
func (s *Store) Touch(hash string) {
	if hash == "" {
		return
	}
	s.mu.Lock()
	s.stale[hash] = s.asked
	s.mu.Unlock()
}

// OnPolled registers a callback for each poll whose list was applied: n is the
// number of torrents rtorrent listed, and has looks a hash up in that list. A
// failed poll, and a suspect list the store keeps waiting on, are not applied
// and call nothing. Callbacks run on the poller's goroutine, after the store's
// lock is released, and must not block.
func (s *Store) OnPolled(fn func(n int, has func(hash string) bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.polled = append(s.polled, fn)
}

// OnFinished registers a callback for each torrent that finishes. Callbacks
// run in registration order on the poller's goroutine, after the store's lock
// is released.
func (s *Store) OnFinished(fn func(client.Torrent)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = append(s.finished, fn)
}

// effective applies the moving override, the tracker's name and the last
// active time. Callers hold s.mu.
func (s *Store) effective(t client.Torrent) client.Torrent {
	t.Tracker = s.tracker[t.Hash]
	// It was moving data at least as late as it finished.
	t.LastActive = max(s.lastActive[t.Hash], t.Finished)
	if s.moving[t.Hash] {
		t.Status = client.StatusMoving
	}
	return t
}

// totals is computed from effective statuses. Callers hold s.mu.
func (s *Store) totals() Totals {
	tot := Totals{Count: len(s.torrents)}
	for h, t := range s.torrents {
		st := t.Status
		if s.moving[h] {
			st = client.StatusMoving
		}
		switch st {
		case client.StatusDownloading:
			tot.Downloading++
		case client.StatusSeeding:
			tot.Seeding++
		case client.StatusStopped:
			tot.Stopped++
		case client.StatusError:
			tot.Errors++
		}
		tot.UpRate += t.UpRate
		tot.DownRate += t.DownRate
	}
	return tot
}

// sample records the total speeds now and drops what is older than rateKeep.
// Callers hold s.mu for writing.
func (s *Store) sample(now time.Time) {
	cut := now.Add(-rateKeep).Unix()
	i := 0
	for i < len(s.rates) && s.rates[i].At < cut {
		i++
	}
	tot := s.totals()
	s.rates = append(s.rates[i:], RateSample{At: now.Unix(), Down: tot.DownRate, Up: tot.UpRate})
}

// Rates returns the total speeds at each applied poll of the last half hour,
// oldest first. A poll rtorrent did not answer leaves a gap.
func (s *Store) Rates() []RateSample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]RateSample(nil), s.rates...)
}

// emit publishes an event at the next revision. A subscriber whose buffer is
// full is closed and dropped. Callers hold s.mu for writing.
func (s *Store) emit(upsert []client.Torrent, remove []string) {
	s.rev++
	ev := Event{
		Rev: s.rev, Upsert: upsert, Remove: remove,
		RtOK: s.rtOK, LastOKAt: s.lastOKAt, Totals: s.totals(), Reason: s.reason,
	}
	for id, ch := range s.subs {
		select {
		case ch <- ev:
		default:
			delete(s.subs, id)
			close(ch)
		}
	}
}

// Snapshot returns a copy of the state, newest torrents first.
func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := make([]client.Torrent, 0, len(s.torrents))
	for _, t := range s.torrents {
		list = append(list, s.effective(t))
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Added != list[j].Added {
			return list[i].Added > list[j].Added
		}
		return list[i].Hash < list[j].Hash
	})
	var stale map[string]bool
	if len(s.stale) > 0 {
		stale = make(map[string]bool, len(s.stale))
		for h := range s.stale {
			stale[h] = true
		}
	}
	return Snapshot{Rev: s.rev, Torrents: list, RtOK: s.rtOK, LastOKAt: s.lastOKAt, Totals: s.totals(), Reason: s.reason, Stale: stale}
}

// Get returns one torrent.
func (s *Store) Get(hash string) (client.Torrent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.torrents[hash]
	if !ok {
		return client.Torrent{}, false
	}
	return s.effective(t), true
}

// SetMoving marks a torrent as being moved (or not). It emits an event for
// that torrent at once; the mark survives polls until cleared.
func (s *Store) SetMoving(hash string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.moving[hash] == on {
		return
	}
	if on {
		if _, known := s.torrents[hash]; !known {
			return // a mark for a torrent we don't have would outlive it
		}
		s.moving[hash] = true
	} else {
		delete(s.moving, hash)
	}
	if t, ok := s.torrents[hash]; ok {
		s.emit([]client.Torrent{s.effective(t)}, nil)
	}
}

// Subscribe returns a channel of events and a cancel func. It does not send
// the current state: call Subscribe, then Snapshot, then apply events whose
// Rev is greater than the snapshot's. If the subscriber falls behind, the
// channel is closed and it must subscribe again.
func (s *Store) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, subscriberBuffer)
	s.mu.Lock()
	id := s.nextSubID
	s.nextSubID++
	s.subs[id] = ch
	s.mu.Unlock()
	cancel := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if c, ok := s.subs[id]; ok {
			delete(s.subs, id)
			close(c)
		}
	}
	return ch, cancel
}
