package state

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
)

const (
	lastPollKey      = "state.lastPollAt"
	persistEvery     = 30 * time.Second
	suspectPollsToOK = 3
	suspectMinPrev   = 20
)

// Run polls once at once and then every interval until ctx is done. A poll
// never starts while another is running.
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	s.Poll(ctx)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Poll(ctx)
		case <-s.resumed:
			s.Poll(ctx)
		}
	}
}

// suspect reports whether a list of n torrents after p looks like a failed
// read rather than a real change: empty, or under half of a list over 20.
func suspect(p, n int) bool {
	return (n == 0 && p > 0) || (p > suspectMinPrev && n < p/2)
}

// Poll reads the torrent list once and applies it.
func (s *Store) Poll(ctx context.Context) {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()

	s.mu.Lock()
	if s.paused {
		// A refused sign-in is asked again only by a person, through Resume.
		s.mu.Unlock()
		return
	}
	s.asked++
	gen := s.asked
	resumeGen := s.resumeGen
	s.mu.Unlock()
	list, err := s.lister.List(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.pollFailed(err, resumeGen)
		return
	}
	s.mu.Lock()
	s.refusedLogged = false
	s.mu.Unlock()

	// Read the stored time before this poll can move it.
	var storedAt int64
	var haveStored bool
	if !s.polledOK {
		if v, ok, err := s.db.Get(lastPollKey); err != nil {
			slog.Error("state: reading last poll time", "err", err)
		} else if ok {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				storedAt, haveStored = n, true
			}
		}
	}

	if !s.activeLoaded {
		// Before the first list is applied, so the times it sends are the kept ones.
		if kept, err := s.db.LastActive(); err != nil {
			slog.Error("state: reading last active times", "err", err)
		} else {
			s.mu.Lock()
			for h, at := range kept {
				if s.lastActive[h] < at {
					s.lastActive[h] = at
				}
			}
			s.mu.Unlock()
			s.activeLoaded = true
		}
	}

	now := s.clock()
	fresh := make(map[string]client.Torrent, len(list))
	for _, t := range list {
		fresh[t.Hash] = t
	}

	s.mu.Lock()
	if suspect(len(s.torrents), len(fresh)) {
		s.suspectStreak++
		if s.suspectStreak < suspectPollsToOK {
			// Keep the list and wait. A suspect answer still proves rtorrent
			// is reachable, so it ends an outage.
			recovered := s.down
			if recovered {
				s.down, s.rtOK, s.lastOKAt, s.reason = false, true, now.Unix(), ""
				s.emit(nil, nil)
			}
			s.mu.Unlock()
			if recovered {
				s.activity(db.Activity{At: now.Unix(), Kind: "rtorrent_up"})
			}
			return
		}
	}
	s.suspectStreak = 0

	var upsert []client.Torrent
	var remove []string
	var done []client.Torrent
	for h, t := range fresh {
		if t.UpRate > 0 || t.DownRate > 0 {
			s.lastActive[h] = now.Unix()
			s.activeDirty[h] = true
			delete(s.activeGone, h)
		}
		prev, had := s.torrents[h]
		if !had || prev != t {
			upsert = append(upsert, s.effective(t))
		}
		switch {
		case !t.Complete:
			s.seenIncomplete[h] = true
		case s.seenIncomplete[h]:
			delete(s.seenIncomplete, h)
			done = append(done, s.effective(t))
		case !s.polledOK && haveStored && t.Finished > storedAt:
			done = append(done, s.effective(t))
		}
	}
	for h := range s.torrents {
		if _, ok := fresh[h]; !ok {
			remove = append(remove, h)
			delete(s.seenIncomplete, h)
			delete(s.moving, h)
			delete(s.tracker, h)
			delete(s.relearn, h)
			if _, ok := s.lastActive[h]; ok {
				delete(s.lastActive, h)
				delete(s.activeDirty, h)
				s.activeGone[h] = true
			}
		}
	}
	recovered := s.down
	changed := len(upsert) > 0 || len(remove) > 0 || !s.rtOK
	s.torrents = fresh
	for h, at := range s.stale {
		if at < gen { // this list was asked for after the change
			delete(s.stale, h)
		}
	}
	s.down, s.rtOK, s.lastOKAt, s.reason = false, true, now.Unix(), ""
	// An empty first answer is not the first look: what finished while Agos
	// was down is reported when the torrents appear.
	s.polledOK = s.polledOK || len(fresh) > 0
	s.sample(now)
	if changed {
		s.emit(upsert, remove)
	}
	cbs := append([]func(client.Torrent){}, s.finished...)
	pcbs := append([]func(int, func(string) bool){}, s.polled...)
	s.mu.Unlock()

	has := func(h string) bool { _, ok := fresh[h]; return ok }
	for _, fn := range pcbs {
		s.callPolled(fn, len(fresh), has)
	}

	if recovered {
		s.activity(db.Activity{At: now.Unix(), Kind: "rtorrent_up"})
	}
	for _, t := range done {
		s.activity(db.Activity{At: now.Unix(), Kind: "finished", Hash: t.Hash, Name: t.Name, Detail: strconv.FormatInt(t.Size, 10)})
		for _, fn := range cbs {
			s.callFinished(fn, t)
		}
	}
	// Not before the first look, or an empty answer at start-up would move the
	// stored time past what finished while Agos was down.
	if s.polledOK && (s.lastPersist.IsZero() || now.Sub(s.lastPersist) >= persistEvery) {
		if err := s.db.Set(lastPollKey, strconv.FormatInt(now.Unix(), 10)); err != nil {
			slog.Error("state: saving last poll time", "err", err)
		} else {
			s.lastPersist = now
		}
		s.saveActive()
	}
}

// saveActive writes the last active times that changed since the last save.
// What fails to save is kept for the next one. Callers hold pollMu.
func (s *Store) saveActive() {
	if !s.activeLoaded {
		return // never write over times that were not read
	}
	s.mu.Lock()
	set := make(map[string]int64, len(s.activeDirty))
	for h := range s.activeDirty {
		set[h] = s.lastActive[h]
	}
	gone := make([]string, 0, len(s.activeGone))
	for h := range s.activeGone {
		gone = append(gone, h)
	}
	s.mu.Unlock()
	if err := s.db.SaveLastActive(set, gone); err != nil {
		slog.Error("state: saving last active times", "err", err)
		return
	}
	s.mu.Lock()
	for h, at := range set {
		if s.lastActive[h] == at {
			delete(s.activeDirty, h)
		}
	}
	for _, h := range gone {
		delete(s.activeGone, h)
	}
	s.mu.Unlock()
}

// pollFailed keeps the torrents, flips RtOK and reports the first failure. A
// refused sign-in also stops the poller, unless a Resume came after this poll
// began: the refusal it met may be the one that retry has just cured.
func (s *Store) pollFailed(err error, resumeGen int) {
	name := clientName(s.lister)
	refused := errors.Is(err, client.ErrSignInRefused)
	reason := ""
	if refused {
		reason = ReasonSignInRefused
	}
	s.mu.Lock()
	logRefusal := refused && !s.refusedLogged
	s.refusedLogged = refused
	s.mu.Unlock()
	switch {
	case !refused:
		slog.Warn("state: "+name+" did not answer", "err", err)
	case logRefusal:
		// Every poll meets the same refusal until someone retries the sign-in,
		// so it is said once.
		slog.Warn("state: " + name + " refused the sign-in")
	}
	s.mu.Lock()
	s.suspectStreak = 0
	first := !s.down
	if refused && s.resumeGen == resumeGen {
		s.paused = true
	}
	if first || s.reason != reason {
		s.down, s.rtOK, s.reason = true, false, reason
		s.emit(nil, nil)
	}
	s.mu.Unlock()
	if first {
		s.activity(db.Activity{At: s.clock().Unix(), Kind: "rtorrent_down", Detail: err.Error()})
	}
}

func (s *Store) activity(a db.Activity) {
	if _, err := s.db.AddActivity(a); err != nil {
		slog.Error("state: writing activity", "kind", a.Kind, "err", err)
	}
}

func (s *Store) callFinished(fn func(client.Torrent), t client.Torrent) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("state: finished callback panicked", "panic", r)
		}
	}()
	fn(t)
}

func (s *Store) callPolled(fn func(int, func(string) bool), n int, has func(string) bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("state: poll callback panicked", "panic", r)
		}
	}()
	fn(n, has)
}
