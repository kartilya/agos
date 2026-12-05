package rt

import (
	"context"
	"slices"
	"testing"
	"time"

	"getagos.app/agos/internal/rt/fake"
)

// quickAnnounceWait makes Stop's wait short enough for a test.
func quickAnnounceWait(t *testing.T, wait time.Duration) {
	t.Helper()
	oldWait, oldPoll := announceWait, announcePoll
	announceWait, announcePoll = wait, time.Millisecond
	t.Cleanup(func() { announceWait, announcePoll = oldWait, oldPoll })
}

func stopIndex(calls []string) int { return slices.Index(calls, "d.stop") }

// A download that has just finished has told its tracker so, and rtorrent 0.15
// breaks that tracker for good if the torrent is stopped before the answer.
func TestStopWaitsForTheTrackerToAnswerTheCompletedAnnounce(t *testing.T) {
	quickAnnounceWait(t, time.Minute)
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", TrackerList: []fake.Tracker{
		{URL: "http://a/announce", Enabled: true},
		{URL: "http://b/announce", Enabled: true, Event: eventCompleted, BusyPolls: 3},
	}})
	if err := c.Stop(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	calls := srv.Calls()
	// Busy for three looks, idle at the fourth: only then the stop.
	if i := stopIndex(calls); i != 4 || !slices.Equal(calls[i:], []string{"d.stop", "d.close"}) {
		t.Errorf("calls = %v, want four tracker checks, then d.stop and d.close", calls)
	}
}

// A scrape or a plain update in flight is harmless, and so is anything the
// tracker has already answered: nothing to wait for.
func TestStopDoesNotWaitForOtherTrackerRequests(t *testing.T) {
	quickAnnounceWait(t, time.Minute)
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", TrackerList: []fake.Tracker{
		{URL: "http://a/announce", Enabled: true, Event: 0, BusyPolls: 50}, // a plain update
		{URL: "http://b/announce", Enabled: true, Event: 4, BusyPolls: 50}, // a scrape
		{URL: "http://c/announce", Enabled: true, Event: eventCompleted},   // answered
	}})
	if err := c.Stop(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	if calls := srv.Calls(); !slices.Equal(calls, []string{"t.multicall", "d.stop", "d.close"}) {
		t.Errorf("calls = %v, want one tracker check, then d.stop and d.close", calls)
	}
}

// A tracker that never answers must not hold the torrent forever.
func TestStopGoesAheadWhenTheTrackerNeverAnswers(t *testing.T) {
	quickAnnounceWait(t, 30*time.Millisecond)
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", TrackerList: []fake.Tracker{
		{URL: "http://a/announce", Enabled: true, Event: eventStopped, BusyPolls: 1 << 30},
	}})
	if err := c.Stop(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	calls := srv.Calls()
	if i := stopIndex(calls); i < 2 || !slices.Equal(calls[i:], []string{"d.stop", "d.close"}) {
		t.Errorf("calls = %v, want several tracker checks, then d.stop and d.close", calls)
	}
}

// If the trackers can't be read, Stop still stops, and a cancelled wait ends.
func TestStopStillStopsWhenTheTrackersCannotBeRead(t *testing.T) {
	quickAnnounceWait(t, time.Minute)
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", TrackerList: []fake.Tracker{{URL: "http://a/announce", Event: eventCompleted, BusyPolls: 9}}})
	srv.Fail("t.multicall", "boom")
	if err := c.Stop(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	if calls := srv.Calls(); !slices.Equal(calls, []string{"t.multicall", "d.stop", "d.close"}) {
		t.Errorf("calls = %v", calls)
	}
}

func TestStopsWaitEndsWhenTheContextDoes(t *testing.T) {
	quickAnnounceWait(t, time.Minute)
	announcePoll = time.Hour
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", TrackerList: []fake.Tracker{{URL: "http://a/announce", Event: eventCompleted, BusyPolls: 1 << 30}}})
	ctx, cancel := context.WithTimeout(bg, 20*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() { c.settleAnnounce(ctx, "H1"); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived its context")
	}
}

// Removing a torrent takes its trackers with it: no wait.
func TestRemoveDoesNotWaitForTheTracker(t *testing.T) {
	quickAnnounceWait(t, time.Minute)
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", TrackerList: []fake.Tracker{{URL: "http://a/announce", Event: eventCompleted, BusyPolls: 1 << 30}}})
	if err := c.stopNow(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	if calls := srv.Calls(); !slices.Equal(calls, []string{"d.stop", "d.close"}) {
		t.Errorf("calls = %v", calls)
	}
}
