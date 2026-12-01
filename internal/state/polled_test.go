package state

import (
	"testing"

	"getagos.app/agos/internal/client"
)

// An empty first list (rtorrent still loading its session) is not the first
// look at the torrents: what finished while Agos was down is still reported
// when they appear, and the stored time is not moved by it.
func TestAnEmptyFirstListDoesNotSpendTheStartupWindow(t *testing.T) {
	r := newRig(t)
	if err := r.d.Set("state.lastPollAt", "5000"); err != nil {
		t.Fatal(err)
	}
	var got []string
	r.s.OnFinished(func(tt client.Torrent) { got = append(got, tt.Hash) })
	r.poll()
	if v := r.d.GetDefault("state.lastPollAt", ""); v != "5000" {
		t.Fatalf("an empty first list moved the stored time to %s", v)
	}
	during := tor("DURING", true)
	during.Finished = 6000
	r.poll(during)
	if len(got) != 1 || got[0] != "DURING" {
		t.Fatalf("callbacks %v", got)
	}
}

// OnPolled hears every poll whose list was applied, with its size and a way
// to look a hash up; a failed poll and a suspect list it waits on are not
// applied, so they are not heard.
func TestOnPolledHearsAppliedPollsOnly(t *testing.T) {
	r := newRig(t)
	type heard struct {
		n   int
		has bool
	}
	var got []heard
	r.s.OnPolled(func(n int, has func(string) bool) { got = append(got, heard{n, has("A")}) })
	r.poll()                // empty, and nothing before it: applied
	r.poll(tor("A", false)) // applied
	r.l.fail()              // failed: not heard
	r.s.Poll(t.Context())
	r.poll()                // suspect after a non-empty list: kept, not heard
	r.poll(tor("B", false)) // applied
	want := []heard{{0, false}, {1, true}, {1, false}}
	if len(got) != len(want) {
		t.Fatalf("heard %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("heard %+v, want %+v", got, want)
		}
	}
}
