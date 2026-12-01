package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/xmlrpc"
)

// fakeClock only moves when a test advances it.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	at time.Time
	ch chan time.Time
	d  time.Duration
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Unix(1_700_000_000, 0)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.timers = append(c.timers, fakeTimer{at: c.now.Add(d), ch: ch, d: d})
	return ch
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	keep := c.timers[:0]
	for _, t := range c.timers {
		if !t.at.After(c.now) {
			t.ch <- c.now
		} else {
			keep = append(keep, t)
		}
	}
	c.timers = keep
}

// waiting returns the durations of the timers that have not fired.
func (c *fakeClock) waiting() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []time.Duration
	for _, t := range c.timers {
		out = append(out, t.d)
	}
	return out
}

func (c *fakeClock) awaitTimer(t *testing.T) time.Duration {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if w := c.waiting(); len(w) > 0 {
			return w[0]
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("queue never waited on the clock")
	return 0
}

func start(t *testing.T) (*Queue, *fakeClock) {
	t.Helper()
	clk := newFakeClock()
	q := New(clk)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("Run did not stop")
		}
	})
	return q, clk
}

func wait(t *testing.T, q *Queue, id string) Update {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := q.Wait(ctx, id)
	if err != nil {
		t.Fatalf("Wait(%s): %v", id, err)
	}
	return u
}

func TestOrderIsPreserved(t *testing.T) {
	q := New(newFakeClock())
	var mu sync.Mutex
	var order []int
	var ids []string
	for i := 0; i < 20; i++ {
		i := i
		ids = append(ids, q.Enqueue(Action{Kind: "x", Do: func(context.Context) error {
			mu.Lock()
			order = append(order, i)
			mu.Unlock()
			return nil
		}}))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Run(ctx)
	for _, id := range ids {
		if u := wait(t, q, id); u.State != "done" {
			t.Fatalf("%s: state %s", id, u.State)
		}
	}
	for i, v := range order {
		if v != i {
			t.Fatalf("order = %v", order)
		}
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] == ids[i-1] {
			t.Fatal("duplicate id")
		}
	}
}

func TestTimeoutThenSuccessIsDoneAfterOneRetry(t *testing.T) {
	q, clk := start(t)
	calls := 0
	id := q.Enqueue(Action{Kind: "stop", Hash: "H", Label: "Stop Show.S01", Do: func(context.Context) error {
		calls++
		if calls == 1 {
			return fmt.Errorf("call: %w", scgi.ErrTimeout)
		}
		return nil
	}})
	if d := clk.awaitTimer(t); d != time.Second {
		t.Fatalf("first back-off = %v", d)
	}
	clk.Advance(time.Second)
	u := wait(t, q, id)
	if u.State != "done" || calls != 2 || u.Attempts != 2 || u.Label != "Stop Show.S01" || u.Hash != "H" || u.Kind != "stop" {
		t.Fatalf("update = %+v calls=%d", u, calls)
	}
	if u.At == 0 {
		t.Fatal("At not set")
	}
}

func TestFaultFailsAtOnceWithMessage(t *testing.T) {
	q, clk := start(t)
	id := q.Enqueue(Action{Kind: "label", Do: func(context.Context) error {
		return &xmlrpc.Fault{Code: -501, Message: "Could not find info-hash."}
	}})
	u := wait(t, q, id)
	if u.State != "failed" || u.Error != "Could not find info-hash." || u.Attempts != 1 {
		t.Fatalf("update = %+v", u)
	}
	if len(clk.waiting()) != 0 {
		t.Fatal("a fault must not be retried")
	}
	id = q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return errors.New("boom") }})
	if u := wait(t, q, id); u.State != "failed" || u.Error != "boom" {
		t.Fatalf("update = %+v", u)
	}
}

func TestBackoffSequence(t *testing.T) {
	q, clk := start(t)
	id := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return scgi.ErrTimeout }})
	var got []time.Duration
	for i := 0; i < 6; i++ {
		d := clk.awaitTimer(t)
		got = append(got, d)
		clk.Advance(d)
		// Let the queue register its next wait before the next loop.
		time.Sleep(5 * time.Millisecond)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 10 * time.Second, 10 * time.Second}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("back-offs = %v, want %v", got, want)
		}
	}
	_ = id
}

func TestTenMinutesOfTimeoutsFails(t *testing.T) {
	q, clk := start(t)
	id := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return scgi.ErrTimeout }})
	res := make(chan Update, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		u, _ := q.Wait(ctx, id)
		res <- u
	}()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case u := <-res:
			if u.State != "failed" || u.Error != "rtorrent didn't answer" {
				t.Fatalf("update = %+v", u)
			}
			if clk.Now().Sub(time.Unix(1_700_000_000, 0)) < 10*time.Minute {
				t.Fatalf("failed too early, after %v", clk.Now().Sub(time.Unix(1_700_000_000, 0)))
			}
			return
		default:
		}
		if w := clk.waiting(); len(w) > 0 {
			clk.Advance(w[0])
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("never failed")
}

func TestPendingListsWhatWaitsDuringAStall(t *testing.T) {
	q, clk := start(t)
	a := q.Enqueue(Action{Kind: "stop", Hash: "A", Label: "Stop A", Do: func(context.Context) error { return scgi.ErrTimeout }})
	b := q.Enqueue(Action{Kind: "start", Hash: "B", Do: func(context.Context) error { return nil }})
	clk.awaitTimer(t)
	p := q.Pending()
	if len(p) != 2 || p[0].ID != a || p[1].ID != b {
		t.Fatalf("pending = %+v", p)
	}
	if p[0].State != "pending" || p[0].Error != "waiting for rtorrent" || p[0].Label != "Stop A" {
		t.Fatalf("first = %+v", p[0])
	}
	if p[1].State != "pending" || p[1].Error != "" {
		t.Fatalf("second = %+v", p[1])
	}
}

func TestRunningStateIsAnnounced(t *testing.T) {
	q := New(newFakeClock())
	ch, cancelSub := q.Subscribe()
	defer cancelSub()
	id := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return nil }})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Run(ctx)
	var states []string
	for len(states) < 3 {
		select {
		case u := <-ch:
			if u.ID == id {
				states = append(states, u.State)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("states so far: %v", states)
		}
	}
	if states[0] != "pending" || states[1] != "running" || states[2] != "done" {
		t.Fatalf("states = %v", states)
	}
}

func TestCancelStopsRunMidWait(t *testing.T) {
	clk := newFakeClock()
	q := New(clk)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	id := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return scgi.ErrTimeout }})
	clk.awaitTimer(t)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return mid-wait")
	}
	p := q.Pending()
	if len(p) != 1 || p[0].ID != id || p[0].State != "pending" {
		t.Fatalf("pending = %+v", p)
	}
}

func TestCancelStopsRunMidAction(t *testing.T) {
	q := New(newFakeClock())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	started := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	q.Enqueue(Action{Kind: "x", Do: func(c context.Context) error {
		close(started)
		<-c.Done()
		return c.Err()
	}})
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return mid-action")
	}
	if p := q.Pending(); len(p) != 1 || p[0].State != "pending" {
		t.Fatalf("pending = %+v", p)
	}
}

func TestPanicFailsTheActionAndTheQueueGoesOn(t *testing.T) {
	q, _ := start(t)
	a := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { panic("oops") }})
	b := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return nil }})
	if u := wait(t, q, a); u.State != "failed" || u.Error == "" {
		t.Fatalf("a = %+v", u)
	}
	if u := wait(t, q, b); u.State != "done" {
		t.Fatalf("b = %+v", u)
	}
}

func TestSlowSubscriberIsDroppedAndCancelIsIdempotent(t *testing.T) {
	q := New(newFakeClock())
	ch, cancel := q.Subscribe()
	for i := 0; i < subscriberBuf+40; i++ {
		q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return nil }})
	}
	n := 0
	for range ch { // drains the buffer, then must see it closed
		n++
		if n > subscriberBuf {
			t.Fatal("more than the buffer")
		}
	}
	cancel()
	cancel()
	_, c2 := q.Subscribe()
	c2()
	c2()
}

func TestWaitUnknownIDAndCancel(t *testing.T) {
	q := New(newFakeClock())
	if _, err := q.Wait(context.Background(), "nope"); err == nil {
		t.Fatal("want error for unknown id")
	}
	id := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return nil }})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := q.Wait(ctx, id); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestEnqueueIsSafeFromManyGoroutines(t *testing.T) {
	q, _ := start(t)
	var wg sync.WaitGroup
	ids := make(chan string, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids <- q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return nil }})
		}()
	}
	wg.Wait()
	close(ids)
	for id := range ids {
		wait(t, q, id)
	}
}

func TestFinishedActionStaysDoneEvenIfTheContextEndedMeanwhile(t *testing.T) {
	q := New(newFakeClock())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	started := make(chan struct{})
	id := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error {
		close(started)
		cancel() // shutdown begins while the action is finishing
		return nil
	}})
	<-started
	<-done
	wctx, wcancel := context.WithTimeout(context.Background(), time.Second)
	defer wcancel()
	u, err := q.Wait(wctx, id)
	if err != nil {
		t.Fatalf("the action never finished: %v", err)
	}
	if u.State != StateDone {
		t.Errorf("state = %q, want done: the work was finished", u.State)
	}
	if p := q.Pending(); len(p) != 0 {
		t.Errorf("a finished action is still pending: %+v", p)
	}
}

func TestSubscriberSurvivesAThousandsEnqueuesWithoutReading(t *testing.T) {
	q := New(newFakeClock()) // not running: each Enqueue only announces "pending"
	ch, cancel := q.Subscribe()
	defer cancel()
	for i := 0; i < 5000; i++ {
		q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return nil }})
	}
	for i := 0; i < 5000; i++ {
		select {
		case _, ok := <-ch:
			if !ok {
				t.Fatalf("subscriber was closed after %d updates", i)
			}
		default:
			t.Fatalf("only %d of 5000 updates were buffered", i)
		}
	}
}

type leftError struct{}

func (leftError) Error() string         { return "inner" }
func (leftError) Unwrap() error         { return scgi.ErrTimeout }
func (leftError) GiveUpMessage() string { return "custom give-up text" }

func TestGiveUpMessageCanComeFromTheError(t *testing.T) {
	q, clk := start(t)
	id := q.Enqueue(Action{Kind: "x", Do: func(context.Context) error { return leftError{} }})
	res := make(chan Update, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		u, _ := q.Wait(ctx, id)
		res <- u
	}()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case u := <-res:
			if u.State != "failed" || u.Error != "custom give-up text" {
				t.Fatalf("update = %+v", u)
			}
			return
		default:
		}
		if w := clk.waiting(); len(w) > 0 {
			clk.Advance(w[0])
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("never failed")
}

type noteErr struct{}

func (noteErr) Error() string    { return "left alone" }
func (noteErr) DoneNote() string { return "left alone" }

// An action that ends with a note is done, not failed, and not retried.
func TestAnActionCanEndDoneWithANote(t *testing.T) {
	q := New(RealClock{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Run(ctx)
	id := q.Enqueue(Action{Kind: "x", Label: "x", Do: func(context.Context) error { return fmt.Errorf("wrapped: %w", noteErr{}) }})
	u, err := q.Wait(ctx, id)
	if err != nil || u.State != StateDone || u.Error != "left alone" || u.Attempts != 1 {
		t.Errorf("%+v %v", u, err)
	}
}

func TestTheQueueNamesTheClientItWaitsFor(t *testing.T) {
	clk := newFakeClock()
	q := New(clk, WithClientName("qBittorrent"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	id := q.Enqueue(Action{Kind: "stop", Hash: "A", Label: "Stop A", Do: func(context.Context) error { return client.ErrUnavailable }})
	clk.awaitTimer(t)
	if p := q.Pending(); len(p) != 1 || p[0].Error != "waiting for qBittorrent" {
		t.Fatalf("pending = %+v", p)
	}
	res := make(chan Update, 1)
	go func() {
		wctx, wcancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer wcancel()
		u, _ := q.Wait(wctx, id)
		res <- u
	}()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case u := <-res:
			if u.State != "failed" || u.Error != "qBittorrent didn't answer" {
				t.Fatalf("update = %+v", u)
			}
			return
		default:
		}
		if w := clk.waiting(); len(w) > 0 {
			clk.Advance(w[0])
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("never failed")
}
