package unstick

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

type fakeRT struct {
	states    map[string]client.CheckState
	restarted []string
	started   []string
	failRead  bool
}

func (f *fakeRT) CheckState(_ context.Context, h string) (client.CheckState, error) {
	if f.failRead {
		return client.CheckState{}, errors.New("no answer")
	}
	return f.states[h], nil
}
func (f *fakeRT) RestartCheck(_ context.Context, h string) error {
	f.restarted = append(f.restarted, h)
	return nil
}
func (f *fakeRT) Start(_ context.Context, h string) error {
	f.started = append(f.started, h)
	return nil
}

type bench struct {
	rt   *fakeRT
	list []client.Torrent
	now  time.Time
	w    *Watcher
}

func newBench() *bench {
	b := &bench{rt: &fakeRT{states: map[string]client.CheckState{}}, now: time.Unix(1_000_000, 0)}
	b.w = &Watcher{RT: b.rt, List: func() []client.Torrent { return b.list }, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return b.now }}
	return b
}

// queue puts a torrent in the list with a check in the given state.
func (b *bench) queue(h string, s client.CheckState) {
	b.list = append(b.list, client.Torrent{Hash: h, Name: h, Hashing: true})
	b.rt.states[h] = s
}

// pass runs one look every Every for d.
func (b *bench) pass(d time.Duration) {
	for end := b.now.Add(d); !b.now.After(end); b.now = b.now.Add(Every) {
		b.w.Tick(context.Background())
	}
}

func TestACheckQueuedAndNeverRunIsRestartedThenStarted(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.pass(Wait - Every)
	if len(b.rt.restarted) != 0 {
		t.Fatalf("restarted before the wait was over: %v", b.rt.restarted)
	}
	b.pass(Every)
	if len(b.rt.restarted) != 1 || b.rt.restarted[0] != "A" {
		t.Fatalf("restarted = %v, want [A]", b.rt.restarted)
	}
	if len(b.rt.started) != 0 {
		t.Fatalf("started while its check was still on: %v", b.rt.started)
	}
	// The check finishes: rtorrent no longer lists it as hashing.
	b.list[0].Hashing = false
	b.w.Tick(context.Background())
	if len(b.rt.started) != 1 || b.rt.started[0] != "A" {
		t.Fatalf("started = %v, want [A]", b.rt.started)
	}
}

func TestATorrentThatWasStoppedIsNotStartedAfterItsCheck(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: false})
	b.pass(Wait)
	b.list[0].Hashing = false
	b.w.Tick(context.Background())
	if len(b.rt.restarted) != 1 || len(b.rt.started) != 0 {
		t.Fatalf("restarted %v, started %v; want one restart and no start", b.rt.restarted, b.rt.started)
	}
}

func TestAQueuedCheckWaitsWhileAnotherIsRunning(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.queue("B", client.CheckState{Queued: true, Running: true, Hashed: 10, Started: true})
	b.pass(30 * time.Minute)
	if len(b.rt.restarted) != 0 {
		t.Fatalf("restarted %v while another check was running", b.rt.restarted)
	}
}

func TestACheckThatMovesIsNotStuck(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	for i := range 10 {
		b.rt.states["A"] = client.CheckState{Queued: true, Started: true, Hashed: int64(i)}
		b.w.Tick(context.Background())
		b.now = b.now.Add(Wait)
	}
	if len(b.rt.restarted) != 0 {
		t.Fatalf("restarted %v though pieces were being read", b.rt.restarted)
	}
}

func TestItGivesUpAfterMaxTries(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.pass(2 * time.Hour)
	if len(b.rt.restarted) != MaxTries {
		t.Fatalf("restarted %d times, want %d", len(b.rt.restarted), MaxTries)
	}
}

func TestNothingIsRestartedWhenAStateCannotBeRead(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.rt.failRead = true
	b.pass(10 * time.Minute)
	if len(b.rt.restarted) != 0 {
		t.Fatalf("restarted %v without knowing the queue's state", b.rt.restarted)
	}
}

func TestATorrentBeingMovedIsLeftAlone(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.list[0].Status = client.StatusMoving
	b.pass(10 * time.Minute)
	if len(b.rt.restarted) != 0 {
		t.Fatalf("restarted %v during a move", b.rt.restarted)
	}
}

func TestACheckItGaveUpOnIsListedUntilItRuns(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.pass(2 * Wait)
	if got := b.w.GivenUp(); len(got) != 0 {
		t.Fatalf("listed %v while it still had tries left", got)
	}
	b.pass(2 * time.Hour)
	got := b.w.GivenUp()
	if len(got) != 1 || got[0].Hash != "A" || got[0].Since == 0 {
		t.Fatalf("given up = %v, want A with a time", got)
	}
	since := got[0].Since
	b.pass(10 * time.Minute)
	if again := b.w.GivenUp(); len(again) != 1 || again[0].Since != since {
		t.Fatalf("given up = %v, want the same entry with its first time %d", again, since)
	}
	b.rt.states["A"] = client.CheckState{Queued: true, Running: true, Started: true}
	b.pass(time.Minute)
	if got := b.w.GivenUp(); len(got) != 0 {
		t.Fatalf("still listed %v though its check is running", got)
	}
}

func TestRetryRestartsAGivenUpCheckAtOnceWithFreshTries(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.pass(2 * time.Hour)
	if b.w.Retry("B") {
		t.Fatal("Retry said yes for a torrent it never gave up on")
	}
	if !b.w.Retry("A") {
		t.Fatal("Retry said no for the check it gave up on")
	}
	if got := b.w.GivenUp(); len(got) != 0 {
		t.Fatalf("still listed %v after Retry", got)
	}
	b.w.Tick(context.Background())
	if len(b.rt.restarted) != MaxTries+1 {
		t.Fatalf("restarted %d times, want one more than %d straight after Retry", len(b.rt.restarted), MaxTries)
	}
	b.pass(2 * time.Hour)
	if len(b.rt.restarted) != 2*MaxTries {
		t.Fatalf("restarted %d times in all, want %d: a fresh set of tries", len(b.rt.restarted), 2*MaxTries)
	}
	if got := b.w.GivenUp(); len(got) != 1 {
		t.Fatalf("given up = %v, want A listed again", got)
	}
}

func TestRetryWakesRun(t *testing.T) {
	b := newBench()
	b.queue("A", client.CheckState{Queued: true, Started: true})
	b.pass(2 * time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.w.Run(ctx, time.Hour); close(done) }()
	b.w.Retry("A")
	deadline := time.After(5 * time.Second)
	for {
		b.w.mu.Lock()
		taken := b.w.asked == nil
		b.w.mu.Unlock()
		if taken {
			break
		}
		select {
		case <-deadline:
			t.Fatal("Run did not look again after Retry")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	<-done
}
