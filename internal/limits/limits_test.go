package limits

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
)

type mem map[string]string

func (m mem) Get(k string) (string, bool, error) { v, ok := m[k]; return v, ok, nil }
func (m mem) Set(k, v string) error              { m[k] = v; return nil }

// box is an rtorrent: a process id and its limits in KiB a second.
type box struct {
	pid, down, up int64
	sets          int
	fail          error
}

func (b *box) PID(context.Context) (int64, error) { return b.pid, b.fail }
func (b *box) SpeedLimits(context.Context) (int64, int64, error) {
	return b.down * 1024, b.up * 1024, nil
}
func (b *box) SetSpeedLimits(_ context.Context, d, u int64) error {
	b.down, b.up, b.sets = d, u, b.sets+1
	return nil
}
func (b *box) restart() { b.pid, b.down, b.up = b.pid+1, 0, 0 }

func keeper(b *box, s mem) *Keeper {
	return &Keeper{RT: b, Store: s, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestNothingIsSetUntilLimitsWereSetHere(t *testing.T) {
	b, s := &box{pid: 10}, mem{}
	if set, err := keeper(b, s).Check(context.Background()); set || err != nil || b.sets != 0 {
		t.Fatalf("set %v, err %v, sets %d", set, err, b.sets)
	}
}

func TestLimitsComeBackAfterARestartAndOnlyThen(t *testing.T) {
	b, s := &box{pid: 10, down: 500, up: 250}, mem{}
	if err := Remember(s, 500, 250, 10); err != nil {
		t.Fatal(err)
	}
	k, ctx := keeper(b, s), context.Background()

	// Same rtorrent: a limit changed somewhere else is left alone.
	b.down = 9000
	if set, _ := k.Check(ctx); set || b.down != 9000 {
		t.Fatalf("a running rtorrent's limits were touched: set %v, down %d", set, b.down)
	}

	b.restart()
	if set, err := k.Check(ctx); !set || err != nil || b.down != 500 || b.up != 250 {
		t.Fatalf("after a restart: set %v, err %v, limits %d and %d", set, err, b.down, b.up)
	}
	if set, _ := k.Check(ctx); set || b.sets != 1 {
		t.Errorf("set again with no restart: sets %d", b.sets)
	}
}

func TestAnUnknownProcessGetsTheLimitsOnce(t *testing.T) {
	b, s := &box{pid: 10}, mem{}
	Remember(s, 0, 300, 0) // the pid could not be read when they were set
	k := keeper(b, s)
	if set, _ := k.Check(context.Background()); !set || b.up != 300 {
		t.Fatalf("set %v, up %d", set, b.up)
	}
	if set, _ := k.Check(context.Background()); set {
		t.Error("set twice")
	}
}

func TestAnRtorrentThatDoesNotAnswerIsTriedAgain(t *testing.T) {
	b, s := &box{pid: 10}, mem{}
	Remember(s, 100, 100, 9)
	k := keeper(b, s)
	b.fail = errors.New("no answer")
	if set, err := k.Check(context.Background()); set || err == nil {
		t.Fatalf("set %v, err %v", set, err)
	}
	b.fail = nil
	if set, _ := k.Check(context.Background()); !set || b.down != 100 {
		t.Errorf("not set once rtorrent answered: down %d", b.down)
	}
}
