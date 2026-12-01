package queue

import (
	"context"
	"errors"
	"sync"
	"testing"
)

type doneNote struct{}

func (doneNote) Error() string    { return "nothing to do" }
func (doneNote) DoneNote() string { return "It was already stopped." }

func TestOnDoneRunsBeforeTheActionIsReportedDone(t *testing.T) {
	q := New(newFakeClock())
	var mu sync.Mutex
	var seen []Update
	q.OnDone(func(u Update) {
		mu.Lock()
		seen = append(seen, u)
		mu.Unlock()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Run(ctx)

	ok := q.Enqueue(Action{Kind: "stop", Hash: "A", Do: func(context.Context) error { return nil }})
	noted := q.Enqueue(Action{Kind: "stop", Hash: "B", Do: func(context.Context) error { return doneNote{} }})
	bad := q.Enqueue(Action{Kind: "stop", Hash: "C", Do: func(context.Context) error { return errors.New("no such torrent") }})

	// Wait returns only after the callback ran, so a reader never sees a
	// done action whose callback has not happened.
	wait(t, q, ok)
	mu.Lock()
	if len(seen) == 0 || seen[0].Hash != "A" || seen[0].State != StateDone {
		t.Fatalf("after the first: %+v", seen)
	}
	mu.Unlock()
	wait(t, q, noted)
	if u := wait(t, q, bad); u.State != StateFailed {
		t.Fatalf("third: %+v", u)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[1].Hash != "B" || seen[1].Error != "It was already stopped." {
		t.Errorf("a failed action called OnDone, or a noted one didn't: %+v", seen)
	}
}
