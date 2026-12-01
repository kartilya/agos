package state

import (
	"context"
	"errors"
	"testing"

	"getagos.app/agos/internal/client"
)

type fakeTrackers struct {
	hosts map[string]string
	asked [][]string
	err   error
}

func (f *fakeTrackers) TrackerHosts(_ context.Context, hashes []string) (map[string]string, error) {
	f.asked = append(f.asked, append([]string(nil), hashes...))
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, h := range hashes {
		if v := f.hosts[h]; v != "" {
			out[h] = v
		}
	}
	return out, nil
}

// Each torrent's tracker is asked for once and shows on the torrent; a new
// torrent is asked about when it appears, and one whose trackers were changed
// is asked about again.
func TestTrackersAreLearnedOnceAndShown(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", true), tor("B", true), tor("C", true))
	src := &fakeTrackers{hosts: map[string]string{"A": "one.example", "B": "two.example"}}
	ch, cancel := r.s.Subscribe()
	defer cancel()

	r.s.learnTrackers(t.Context(), src)
	if len(src.asked) != 1 || len(src.asked[0]) != 3 {
		t.Fatalf("asked %v, want one call for three torrents", src.asked)
	}
	ev := <-ch
	if len(ev.Upsert) != 2 {
		t.Fatalf("announced %d torrents, want the two with a tracker", len(ev.Upsert))
	}
	for h, want := range map[string]string{"A": "one.example", "B": "two.example", "C": ""} {
		if got, _ := r.s.Get(h); got.Tracker != want {
			t.Errorf("%s tracker = %q, want %q", h, got.Tracker, want)
		}
	}
	for _, tt := range r.s.Snapshot().Torrents {
		if tt.Hash == "A" && tt.Tracker != "one.example" {
			t.Errorf("snapshot tracker = %q", tt.Tracker)
		}
	}

	// Nothing new: nothing asked. A poll keeps the names.
	r.s.learnTrackers(t.Context(), src)
	r.poll(tor("A", true), tor("B", true), tor("C", true), tor("D", false))
	if len(src.asked) != 1 {
		t.Fatalf("asked again with nothing new: %v", src.asked)
	}
	if got, _ := r.s.Get("A"); got.Tracker != "one.example" {
		t.Fatalf("a poll dropped the tracker: %q", got.Tracker)
	}

	src.hosts["D"] = "one.example"
	r.s.learnTrackers(t.Context(), src)
	if len(src.asked) != 2 || len(src.asked[1]) != 1 || src.asked[1][0] != "D" {
		t.Fatalf("asked %v, want only the new torrent", src.asked)
	}

	// Its trackers were changed: the old name stays until the new answer.
	src.hosts["A"] = "three.example"
	r.s.ForgetTracker("A")
	if got, _ := r.s.Get("A"); got.Tracker != "one.example" {
		t.Fatalf("forgetting blanked the tracker: %q", got.Tracker)
	}
	r.s.learnTrackers(t.Context(), src)
	if got, _ := r.s.Get("A"); got.Tracker != "three.example" {
		t.Fatalf("after relearning: %q", got.Tracker)
	}

	// A removed torrent is forgotten, and asked about afresh if it returns.
	r.poll(tor("B", true), tor("C", true), tor("D", false))
	r.poll(tor("A", true), tor("B", true), tor("C", true), tor("D", false))
	if got, _ := r.s.Get("A"); got.Tracker != "" {
		t.Fatalf("a torrent that came back kept %q", got.Tracker)
	}
}

// When rtorrent does not answer, nothing is recorded and the next round asks again.
func TestTrackersAreAskedAgainAfterAFailure(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", true))
	src := &fakeTrackers{hosts: map[string]string{"A": "one.example"}, err: errors.New("down")}
	r.s.learnTrackers(t.Context(), src)
	if got, _ := r.s.Get("A"); got.Tracker != "" {
		t.Fatalf("tracker %q after a failed call", got.Tracker)
	}
	src.err = nil
	r.s.learnTrackers(t.Context(), src)
	if got, _ := r.s.Get("A"); got.Tracker != "one.example" || len(src.asked) != 2 {
		t.Fatalf("tracker %q after %d calls", got.Tracker, len(src.asked))
	}
}

// A long list is asked about in batches.
func TestTrackersAreAskedInBatches(t *testing.T) {
	r := newRig(t)
	src := &fakeTrackers{hosts: map[string]string{}}
	var list []client.Torrent
	for i := range trackerBatch + 5 {
		h := "H" + string(rune('A'+i/26)) + string(rune('A'+i%26))
		src.hosts[h] = "one.example"
		list = append(list, tor(h, true))
	}
	r.poll(list...)
	r.s.learnTrackers(t.Context(), src)
	if len(src.asked) != 2 || len(src.asked[0]) != trackerBatch || len(src.asked[1]) != 5 {
		t.Fatalf("batches %d, want two (%d and 5)", len(src.asked), trackerBatch)
	}
}
