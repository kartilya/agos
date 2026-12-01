package state

import (
	"context"
	"log/slog"
	"time"

	"getagos.app/agos/internal/client"
)

// TrackerLister names the tracker of each torrent it is asked about;
// *rt.Client satisfies it.
type TrackerLister interface {
	TrackerHosts(ctx context.Context, hashes []string) (map[string]string, error)
}

const (
	// trackerBatch is how many torrents one call to rtorrent asks about.
	trackerBatch = 50
	// trackerPause is the wait between calls, so learning the trackers of a
	// long list never holds rtorrent for long at a stretch.
	trackerPause = 100 * time.Millisecond
)

// RunTrackers learns which tracker each torrent uses, a batch at a time, and
// keeps Torrent.Tracker filled in: every torrent once, a new one when it
// appears, and one again after ForgetTracker. rtorrent's list does not carry
// trackers and asking for them at every poll would be too much, so the store
// remembers them. It looks for work every interval until ctx is done.
func (s *Store) RunTrackers(ctx context.Context, src TrackerLister, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		s.learnTrackers(ctx, src)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// learnTrackers asks about every torrent whose tracker is not known. It stops
// at the first call rtorrent does not answer; the next round tries again.
func (s *Store) learnTrackers(ctx context.Context, src TrackerLister) {
	for ctx.Err() == nil {
		hashes := s.unknownTrackers(trackerBatch)
		if len(hashes) == 0 {
			return
		}
		hosts, err := src.TrackerHosts(ctx, hashes)
		if err != nil {
			if ctx.Err() == nil {
				slog.Debug("state: "+clientName(src)+" did not list trackers", "err", err)
			}
			return
		}
		s.setTrackers(hashes, hosts)
		select {
		case <-ctx.Done():
		case <-time.After(trackerPause):
		}
	}
}

// unknownTrackers returns up to n torrents whose tracker has not been asked
// for, or was forgotten.
func (s *Store) unknownTrackers(n int) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []string
	for h := range s.torrents {
		if _, known := s.tracker[h]; known && !s.relearn[h] {
			continue
		}
		if out = append(out, h); len(out) == n {
			break
		}
	}
	return out
}

// setTrackers records what was learned about asked: a torrent missing from
// hosts has no tracker. Torrents whose tracker changed are announced.
func (s *Store) setTrackers(asked []string, hosts map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var upsert []client.Torrent
	for _, h := range asked {
		delete(s.relearn, h)
		t, ok := s.torrents[h]
		if !ok {
			continue // removed while we asked
		}
		was, known := s.tracker[h]
		s.tracker[h] = hosts[h]
		if !known || was != hosts[h] {
			if hosts[h] != "" || was != "" {
				upsert = append(upsert, s.effective(t))
			}
		}
	}
	if len(upsert) > 0 {
		s.emit(upsert, nil)
	}
}

// ForgetTracker says a torrent's trackers were just changed, so its tracker
// is asked for again. The old name shows until the answer comes.
func (s *Store) ForgetTracker(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.torrents[hash]; ok {
		s.relearn[hash] = true
	}
}
