package shadow

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/rules"
)

const t0 = 1_700_000_000

type rig struct {
	t     *testing.T
	d     *db.DB
	tr    *Tracker
	now   int64
	saved []db.Saved
}

func newRig(t *testing.T) *rig {
	d, err := db.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	r := &rig{t: t, d: d, now: t0}
	r.tr = New(d, func() time.Time { return time.Unix(r.now, 0) })
	return r
}

// rule adds an old TV rule: finished TV torrents finished more than 3 weeks ago.
func (r *rig) rule() db.Saved { return r.ruleAt(t0 - 1000) }

func (r *rig) ruleAt(created int64) db.Saved {
	s := rules.Sentence{Label: ptr("TV"), State: rules.StateFinished,
		Age: &rules.Age{Clock: "finished", Op: "more", N: 3, Unit: "weeks"}}
	raw, _ := json.Marshal(s)
	row := db.Saved{Name: "Old TV", Sentence: string(raw), Action: rules.ActionRemoveData, Enabled: true, Created: created}
	id, err := r.d.CreateSaved(row)
	if err != nil {
		r.t.Fatal(err)
	}
	row.ID = id
	r.saved = append(r.saved, row)
	return row
}

func ptr(s string) *string { return &s }

func (r *rig) observe(hold string, ts ...client.Torrent) { r.tr.Observe(ts, hold) }

func (r *rig) report() Report {
	picks, err := r.d.RulePicks(r.saved[0].ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return Summarise(picks, r.saved[0].Created, r.now)
}

func tv(hash, label string, finishedAgo int64) client.Torrent {
	return client.Torrent{Hash: hash, Name: hash, Label: label, Size: 10, Complete: true,
		Status: client.StatusSeeding, Finished: t0 - finishedAgo}
}

const day = 86400

func TestFirstObserveOnlyRemembers(t *testing.T) {
	r := newRig(t)
	r.rule()
	r.observe("", tv("a", "TV", 30*day), tv("b", "TV", 1*day))
	if got := r.report(); got.Removed != 0 || got.Missed != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestPickedThenRemoved(t *testing.T) {
	r := newRig(t)
	r.rule()
	r.observe("", tv("a", "TV", 30*day), tv("keep", "Movies", 30*day))
	r.now += 5
	r.observe("", tv("keep", "Movies", 30*day))
	if got := r.report(); got.Picked != 1 || got.Removed != 1 || got.Missed != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestRemovedButNeverPicked(t *testing.T) {
	r := newRig(t)
	r.rule()
	r.observe("", tv("a", "TV", 1*day), tv("m", "Movies", 30*day), tv("z", "TV", 30*day))
	r.now += 5
	r.observe("", tv("z", "TV", 30*day))
	if got := r.report(); got.Missed != 1 {
		t.Fatalf("TV: %+v", got)
	}
	picks, _ := r.d.RulePicks(r.saved[0].ID)
	for _, p := range picks {
		if p.Hash == "m" {
			t.Fatal("a Movies torrent was recorded")
		}
	}
}

func TestHeldTorrentIsNotAMiss(t *testing.T) {
	r := newRig(t)
	r.rule()
	r.observe("keep", tv("a", "Keep", 1*day), tv("b", "TV", 1*day))
	r.now += 5
	r.observe("keep", tv("b", "TV", 1*day))
	if got := r.report(); got.Missed != 0 || got.Picked != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestMissOnlyAfterTheRuleExisted(t *testing.T) {
	r := newRig(t)
	r.ruleAt(t0 + 100)
	r.observe("", tv("a", "TV", 1*day), tv("b", "TV", 1*day))
	r.now += 5 // still before created
	r.observe("", tv("b", "TV", 1*day))
	if got := r.report(); got.Missed != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestStillHereAfterTwoDays(t *testing.T) {
	r := newRig(t)
	r.rule()
	r.observe("", tv("a", "TV", 30*day))
	r.now = t0 + 47*3600
	r.observe("", tv("a", "TV", 30*day))
	if got := r.report(); got.StillHere != 0 || got.Picked != 1 {
		t.Fatalf("47h %+v", got)
	}
	r.now = t0 + 49*3600
	r.observe("", tv("a", "TV", 30*day))
	if got := r.report(); got.StillHere != 1 {
		t.Fatalf("49h %+v", got)
	}
}

func TestReadyAfterSevenDays(t *testing.T) {
	picks := []db.RulePick{}
	since := int64(t0)
	if Summarise(picks, since, since+6*day+23*3600).Ready {
		t.Error("ready too early")
	}
	if !Summarise(picks, since, since+7*day).Ready {
		t.Error("not ready at seven days")
	}
}

func TestTorrentThatComesBack(t *testing.T) {
	r := newRig(t)
	r.rule()
	a, m := tv("a", "TV", 30*day), tv("m", "TV", 1*day)
	r.observe("", a, m)
	r.now += 5
	r.observe("", tv("x", "Movies", 1))
	r.now += 5
	r.observe("", a, m, tv("x", "Movies", 1))
	if got := r.report(); got.Removed != 0 || got.Missed != 0 || got.Picked != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestAnEmptyListIsNotARemovalOfEverything(t *testing.T) {
	r := newRig(t)
	r.rule()
	var list []client.Torrent
	for i := 0; i < 30; i++ {
		list = append(list, tv(fmt.Sprint("h", i), "TV", 1*day))
	}
	r.observe("", list...)
	r.now += 5
	r.observe("") // rtorrent down
	if got := r.report(); got.Missed != 0 || got.Removed != 0 {
		t.Fatalf("empty: %+v", got)
	}
	r.observe("", list[0:3]...) // less than half, more than 20 missing
	if got := r.report(); got.Missed != 0 {
		t.Fatalf("big drop: %+v", got)
	}
	r.observe("", list...)
	if got := r.report(); got.Missed != 0 || got.Removed != 0 {
		t.Fatalf("same as before: %+v", got)
	}
}

func TestHeldTorrentIsNeverPicked(t *testing.T) {
	r := newRig(t)
	// No label condition: the held torrent would match if the hold were ignored.
	sen := rules.Sentence{State: rules.StateFinished,
		Age: &rules.Age{Clock: "finished", Op: "more", N: 3, Unit: "weeks"}}
	raw, _ := json.Marshal(sen)
	row := db.Saved{Name: "Any old", Sentence: string(raw), Action: rules.ActionRemove, Enabled: true, Created: t0 - 1000}
	id, err := r.d.CreateSaved(row)
	if err != nil {
		t.Fatal(err)
	}
	row.ID = id
	r.saved = append(r.saved, row)
	held := tv("h", "keep", 30*day)
	if !rules.Match(sen, held, t0) {
		t.Fatal("the test's held torrent must match the sentence")
	}
	r.observe("keep", held, tv("twin", "other", 30*day))
	picks, _ := r.d.RulePicks(id)
	if len(picks) != 1 || picks[0].Hash != "twin" {
		t.Fatalf("%+v", picks)
	}
}

func TestARuleIsRecordedForNineDays(t *testing.T) {
	r := newRig(t)
	row := r.rule()
	r.observe("", tv("a", "TV", 30*day))
	before := r.report()
	r.now = row.Created + 9*day - 1
	r.observe("", tv("a", "TV", 30*day), tv("b", "TV", 30*day))
	if got := r.report(); got.Picked != 2 {
		t.Fatalf("just inside: %+v", got)
	}
	frozen := r.report()
	r.now = row.Created + 9*day + 1
	r.observe("", tv("a", "TV", 30*day), tv("b", "TV", 30*day), tv("c", "TV", 30*day))
	r.now++
	r.observe("", tv("c", "TV", 30*day))
	got := r.report()
	got.Ready, frozen.Ready = false, false
	if got != frozen {
		t.Fatalf("report changed after nine days: %+v then %+v (first %+v)", frozen, got, before)
	}
}

func TestPollKeepsOneAndRunStops(t *testing.T) {
	r := newRig(t)
	trigger := make(chan struct{}, 1)
	for i := 0; i < 5; i++ {
		Poll(trigger)
	}
	if len(trigger) != 1 {
		t.Fatalf("%d polls waiting", len(trigger))
	}
	<-trigger

	entered, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.tr.Run(ctx, trigger, func() ([]client.Torrent, string) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				entered <- struct{}{}
				<-release
			}
			return nil, ""
		})
		close(done)
	}()
	Poll(trigger)
	<-entered // the first is being recorded
	for i := 0; i < 5; i++ {
		Poll(trigger) // one waits, the rest are dropped
	}
	close(release)
	deadline := time.After(2 * time.Second)
	for {
		mu.Lock()
		n := calls
		mu.Unlock()
		if n == 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("calls = %d, want 2", n)
		case <-time.After(5 * time.Millisecond):
		}
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
	mu.Unlock()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}
