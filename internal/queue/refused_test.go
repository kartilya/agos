package queue

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

// An action that meets a refused sign-in is retried later, never failed for
// good at once; the retry is the client's own, which sends nothing while the
// sign-in stays refused.
func TestARefusedSignInIsRetriedLater(t *testing.T) {
	clk := newFakeClock()
	q := New(clk, WithClientName("qBittorrent"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	var calls atomic.Int64
	refused := fmt.Errorf("%w: %w: qBittorrent did not accept the user name and password", client.ErrSignInRefused, client.ErrUnavailable)
	id := q.Enqueue(Action{Kind: "stop", Hash: "A", Label: "Stop A", Do: func(context.Context) error {
		if calls.Add(1) < 3 {
			return refused
		}
		return nil
	}})
	clk.awaitTimer(t)
	if p := q.Pending(); len(p) != 1 || p[0].State != StatePending || p[0].Error != "waiting for qBittorrent" {
		t.Fatalf("pending = %+v", p)
	}
	for calls.Load() < 3 {
		if w := clk.waiting(); len(w) > 0 {
			clk.Advance(w[0])
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	if u := wait(t, q, id); u.State != StateDone {
		t.Fatalf("update = %+v", u)
	}
}
