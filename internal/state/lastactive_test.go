package state

import (
	"context"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

func lastActive(s *Store, hash string) int64 {
	for _, t := range s.Snapshot().Torrents {
		if t.Hash == hash {
			return t.LastActive
		}
	}
	return -1
}

// A torrent's last active time is the last poll that saw it moving data; one
// that never moved has none.
func TestLastActiveIsTheLastPollWithASpeed(t *testing.T) {
	r := newRig(t)
	a, b := tor("A", true), tor("B", true)
	a.UpRate = 50
	start := r.clock.t.Unix()
	r.poll(a, b)
	if got := lastActive(r.s, "A"); got != start {
		t.Fatalf("A active at %d, want %d", got, start)
	}
	if got := lastActive(r.s, "B"); got != 0 {
		t.Fatalf("B active at %d, want never", got)
	}

	r.clock.t = r.clock.t.Add(time.Minute)
	a.UpRate = 0
	b.DownRate = 9
	r.poll(a, b)
	if got := lastActive(r.s, "A"); got != start {
		t.Fatalf("idle A moved to %d, want %d", got, start)
	}
	if got := lastActive(r.s, "B"); got != start+60 {
		t.Fatalf("B active at %d, want %d", got, start+60)
	}
}

// A torrent Agos has not seen moving was active at least when it finished.
func TestLastActiveIsNeverBeforeTheFinish(t *testing.T) {
	r := newRig(t)
	a := tor("A", true)
	a.Finished = 1_600_000_000
	r.poll(a)
	if got := lastActive(r.s, "A"); got != 1_600_000_000 {
		t.Fatalf("A active at %d, want its finish", got)
	}
}

// The times survive a restart, and a removed torrent's is forgotten.
func TestLastActiveIsKeptAcrossRestarts(t *testing.T) {
	r := newRig(t)
	a, b := tor("A", true), tor("B", true)
	a.UpRate, b.UpRate = 50, 7
	start := r.clock.t.Unix()
	r.poll(a, b) // the first poll saves

	a.UpRate, b.UpRate = 0, 0
	again := New(r.l, r.d, r.clock.now)
	r.l.push([]client.Torrent{a, b})
	again.Poll(context.Background())
	if got := lastActive(again, "A"); got != start {
		t.Fatalf("after a restart A active at %d, want %d", got, start)
	}

	// B is removed; the next save drops it.
	r.clock.t = r.clock.t.Add(persistEvery)
	r.l.push([]client.Torrent{a})
	again.Poll(context.Background())
	kept, err := r.d.LastActive()
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 || kept["A"] != start {
		t.Fatalf("kept %v, want only A at %d", kept, start)
	}
}

// Times seen between saves are not written at every poll.
func TestLastActiveIsSavedWithThePollTime(t *testing.T) {
	r := newRig(t)
	a := tor("A", true)
	r.poll(a) // saves: nothing active yet
	a.UpRate = 5
	r.clock.t = r.clock.t.Add(5 * time.Second)
	r.poll(a)
	if kept, _ := r.d.LastActive(); len(kept) != 0 {
		t.Fatalf("saved between saves: %v", kept)
	}
	r.clock.t = r.clock.t.Add(persistEvery)
	r.poll(a)
	if kept, _ := r.d.LastActive(); kept["A"] != r.clock.t.Unix() {
		t.Fatalf("kept %v, want A at %d", kept, r.clock.t.Unix())
	}
}
