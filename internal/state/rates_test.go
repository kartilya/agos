package state

import (
	"testing"
	"time"
)

// Each applied poll leaves one sample of the total speeds; a poll rtorrent did
// not answer leaves none, and samples over half an hour old are dropped.
func TestRatesKeepsTheLastHalfHourOfAppliedPolls(t *testing.T) {
	r := newRig(t)
	a, b := tor("A", false), tor("B", true)
	a.DownRate, b.UpRate = 300, 40
	start := r.clock.t.Unix()
	r.poll(a, b)

	r.clock.t = r.clock.t.Add(5 * time.Second)
	r.l.fail()
	r.s.Poll(t.Context())

	r.clock.t = r.clock.t.Add(5 * time.Second)
	a.DownRate = 0
	r.poll(a, b)
	want := []RateSample{{At: start, Down: 300, Up: 40}, {At: start + 10, Down: 0, Up: 40}}
	got := r.s.Rates()
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("rates %+v, want %+v", got, want)
	}

	r.clock.t = r.clock.t.Add(rateKeep)
	r.poll(a, b)
	got = r.s.Rates()
	if len(got) != 2 || got[0].At != start+10 {
		t.Fatalf("after half an hour: %+v", got)
	}
}
