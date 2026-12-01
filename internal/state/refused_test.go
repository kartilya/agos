package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
)

var errRefused = fmt.Errorf("%w: %w: qBittorrent did not accept the user name and password", client.ErrSignInRefused, client.ErrUnavailable)

// counting is a lister that answers from a script and counts its calls.
type counting struct {
	mu    sync.Mutex
	calls atomic.Int64
	err   error
	list  []client.Torrent
	gate  chan struct{} // when set, List waits for it before answering
}

func (c *counting) List(ctx context.Context) ([]client.Torrent, error) {
	c.calls.Add(1)
	c.mu.Lock()
	gate, err, list := c.gate, c.err, c.list
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return list, err
}

func (c *counting) set(err error, list ...client.Torrent) {
	c.mu.Lock()
	c.err, c.list = err, list
	c.mu.Unlock()
}

func newCounting(t *testing.T) (*Store, *counting, *db.DB) {
	t.Helper()
	r := newRig(t)
	l := &counting{}
	return New(l, r.d, r.clock.now), l, r.d
}

func TestSignInRefusedStopsPolling(t *testing.T) {
	s, l, _ := newCounting(t)
	l.set(errRefused)
	const every = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx, every); close(done) }()
	time.Sleep(5 * every)
	if n := l.calls.Load(); n != 1 {
		t.Fatalf("List was called %d times over 5 intervals after a refusal, want 1", n)
	}
	if s.Snapshot().Reason != "signin_refused" {
		t.Fatal("the store does not say why it stopped")
	}

	// Resume polls at once, without waiting for the next tick.
	l.set(nil, tor("A", true))
	s.Resume()
	deadline := time.Now().Add(2 * time.Second)
	for !s.Snapshot().RtOK && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	snap := s.Snapshot()
	if !snap.RtOK || snap.Reason != "" || len(snap.Torrents) != 1 {
		t.Fatalf("after Resume: RtOK %v, reason %q, %d torrents", snap.RtOK, snap.Reason, len(snap.Torrents))
	}
	cancel()
	<-done
}

func TestARefusalAgainAfterResumeStopsAgain(t *testing.T) {
	s, l, _ := newCounting(t)
	l.set(errRefused)
	s.Poll(context.Background())
	s.Poll(context.Background())
	if n := l.calls.Load(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	s.Resume()
	s.Poll(context.Background())
	s.Poll(context.Background())
	if n := l.calls.Load(); n != 2 {
		t.Fatalf("calls = %d, want 2: one more after Resume, then stopped again", n)
	}
}

// A poll that began before Resume must not stop the poller again with the
// refusal it was answered under.
func TestAPollAskedBeforeResumeDoesNotRestopIt(t *testing.T) {
	s, l, _ := newCounting(t)
	l.set(errRefused)
	s.Poll(context.Background())
	s.Resume() // the person retried; this poll is the one that follows
	l.gate = make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.Poll(context.Background()) }()
	for l.calls.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	s.Resume() // the retry worked while that poll was still waiting
	close(l.gate)
	wg.Wait()
	l.set(nil, tor("A", true))
	s.Poll(context.Background())
	if !s.Snapshot().RtOK {
		t.Fatal("the poller stayed stopped after a retry that worked")
	}
}

func TestReasonReachesTheEventStream(t *testing.T) {
	s, l, d := newCounting(t)
	l.set(nil, tor("A", true))
	s.Poll(context.Background())
	ch, cancel := s.Subscribe()
	defer cancel()

	l.set(errRefused)
	s.Poll(context.Background())
	ev := next(t, ch)
	if ev.RtOK || ev.Reason != "signin_refused" {
		t.Fatalf("event = rtOK %v reason %q", ev.RtOK, ev.Reason)
	}
	raw, _ := json.Marshal(ev)
	if !strings.Contains(string(raw), `"reason":"signin_refused"`) {
		t.Errorf("event JSON = %s", raw)
	}
	snap := s.Snapshot()
	if snap.RtOK || snap.Reason != "signin_refused" || len(snap.Torrents) != 1 {
		t.Errorf("snapshot = rtOK %v reason %q, %d torrents (the list is kept)", snap.RtOK, snap.Reason, len(snap.Torrents))
	}
	// One rtorrent_down row, as for any failed poll.
	acts, err := d.ListActivity(0, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	down := 0
	for _, a := range acts {
		if a.Kind == "rtorrent_down" {
			down++
		}
	}
	if down != 1 {
		t.Errorf("%d rtorrent_down rows, want 1", down)
	}

	// Once it works again the reason goes, in the event too.
	l.set(nil, tor("A", true))
	s.Resume()
	s.Poll(context.Background())
	ev = next(t, ch)
	if !ev.RtOK || ev.Reason != "" {
		t.Fatalf("event after recovery = rtOK %v reason %q", ev.RtOK, ev.Reason)
	}
	raw, _ = json.Marshal(ev)
	if strings.Contains(string(raw), "reason") {
		t.Errorf("a healthy event carries a reason: %s", raw)
	}
}

func TestAPlainFailureHasNoReasonAndKeepsPolling(t *testing.T) {
	s, l, _ := newCounting(t)
	l.set(errors.New("down"))
	for i := 0; i < 3; i++ {
		s.Poll(context.Background())
	}
	if n := l.calls.Load(); n != 3 {
		t.Fatalf("calls = %d, want 3", n)
	}
	if s.Snapshot().Reason != "" {
		t.Errorf("reason = %q", s.Snapshot().Reason)
	}
	raw, _ := json.Marshal(s.Snapshot())
	if strings.Contains(string(raw), "reason") {
		t.Errorf("snapshot JSON carries a reason: %s", raw)
	}
}
