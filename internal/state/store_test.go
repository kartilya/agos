package state

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
)

type result struct {
	list []client.Torrent
	err  error
}

// scripted returns its queued results in order, then repeats the last one.
type scripted struct {
	mu    sync.Mutex
	queue []result
	last  result
}

func (s *scripted) push(list []client.Torrent) { s.add(result{list: list}) }
func (s *scripted) fail()                      { s.add(result{err: errors.New("down")}) }
func (s *scripted) add(r result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = append(s.queue, r)
}

func (s *scripted) List(context.Context) ([]client.Torrent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) > 0 {
		s.last, s.queue = s.queue[0], s.queue[1:]
	}
	return append([]client.Torrent(nil), s.last.list...), s.last.err
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type rig struct {
	t     *testing.T
	s     *Store
	l     *scripted
	d     *db.DB
	clock *clock
}

func newRig(t *testing.T) *rig {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	l := &scripted{}
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	return &rig{t: t, s: New(l, d, c.now), l: l, d: d, clock: c}
}

// poll queues a result and runs one poll.
func (r *rig) poll(list ...client.Torrent) {
	r.l.push(list)
	r.s.Poll(context.Background())
}

func (r *rig) kinds() []string {
	acts, err := r.d.ListActivity(0, 100, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for i := len(acts) - 1; i >= 0; i-- {
		out = append(out, acts[i].Kind)
	}
	return out
}

func tor(hash string, complete bool) client.Torrent {
	t := client.Torrent{Hash: hash, Name: "n-" + hash, Size: 100, Complete: complete, Active: true, Added: 1000}
	if complete {
		t.Done = 100
	}
	t.Status = rt.DeriveStatus(t)
	return t
}

func many(n int) []client.Torrent {
	out := make([]client.Torrent, n)
	for i := range out {
		out[i] = tor(fmt.Sprintf("H%05d", i), true)
	}
	return out
}

func next(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("channel closed")
		}
		return ev
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

func none(t *testing.T, ch <-chan Event) {
	t.Helper()
	select {
	case ev := <-ch:
		t.Fatalf("unexpected event %+v", ev)
	default:
	}
}

func TestOnlyUpRateChangedUpsertsThatTorrent(t *testing.T) {
	r := newRig(t)
	a, b := tor("A", false), tor("B", true)
	r.poll(a, b)
	ch, cancel := r.s.Subscribe()
	defer cancel()
	a.UpRate = 500
	r.poll(a, b)
	ev := next(t, ch)
	if len(ev.Upsert) != 1 || ev.Upsert[0].Hash != "A" || len(ev.Remove) != 0 {
		t.Fatalf("event %+v", ev)
	}
	if ev.Totals.UpRate != 500 {
		t.Fatalf("totals %+v", ev.Totals)
	}
	r.poll(a, b) // nothing changed
	none(t, ch)
}

func TestRevRisesByOnePerEvent(t *testing.T) {
	r := newRig(t)
	ch, cancel := r.s.Subscribe()
	defer cancel()
	r.poll(tor("A", false))
	r.poll(tor("A", false), tor("B", false))
	r.l.fail()
	r.s.Poll(context.Background())
	for want := int64(1); want <= 3; want++ {
		if ev := next(t, ch); ev.Rev != want {
			t.Fatalf("rev %d, want %d", ev.Rev, want)
		}
	}
	if got := r.s.Snapshot().Rev; got != 3 {
		t.Fatalf("snapshot rev %d", got)
	}
}

func TestFinishedNeedsAnEarlierIncompletePoll(t *testing.T) {
	r := newRig(t)
	var got []string
	r.s.OnFinished(func(tt client.Torrent) { got = append(got, tt.Hash) })
	r.poll(tor("OLD", true), tor("NEW", false))
	r.poll(tor("OLD", true), tor("NEW", true), tor("LATE", true))
	r.poll(tor("OLD", true), tor("NEW", true), tor("LATE", true))
	if len(got) != 1 || got[0] != "NEW" {
		t.Fatalf("callbacks %v", got)
	}
	if k := r.kinds(); len(k) != 1 || k[0] != "finished" {
		t.Fatalf("activity %v", k)
	}
	acts, _ := r.d.ListActivity(0, 10, nil)
	if acts[0].Hash != "NEW" || acts[0].Name != "n-NEW" || acts[0].At != r.clock.t.Unix() || acts[0].Detail != strconv.FormatInt(tor("NEW", true).Size, 10) {
		t.Fatalf("activity %+v", acts[0])
	}
}

func TestStartupReportsTorrentsFinishedWhileAgosWasDown(t *testing.T) {
	r := newRig(t)
	if err := r.d.Set("state.lastPollAt", "5000"); err != nil {
		t.Fatal(err)
	}
	var got []string
	r.s.OnFinished(func(tt client.Torrent) { got = append(got, tt.Hash) })
	during, before := tor("DURING", true), tor("BEFORE", true)
	during.Finished, before.Finished = 6000, 4000
	r.poll(during, before)
	r.poll(during, before)
	if len(got) != 1 || got[0] != "DURING" {
		t.Fatalf("callbacks %v", got)
	}
	if k := r.kinds(); len(k) != 1 || k[0] != "finished" {
		t.Fatalf("activity %v", k)
	}
}

func TestStartupReportsNothingWithoutAStoredTime(t *testing.T) {
	r := newRig(t)
	var n int
	r.s.OnFinished(func(client.Torrent) { n++ })
	c := tor("C", true)
	c.Finished = 6000
	r.poll(c)
	if n != 0 || len(r.kinds()) != 0 {
		t.Fatalf("reported %d, activity %v", n, r.kinds())
	}
}

func TestLastPollAtIsWrittenOnFirstSuccessThenEvery30Seconds(t *testing.T) {
	r := newRig(t)
	read := func() string { return r.d.GetDefault("state.lastPollAt", "") }
	start := r.clock.t.Unix()
	r.poll(tor("A", false))
	if read() != strconv.FormatInt(start, 10) {
		t.Fatalf("first write %q", read())
	}
	r.clock.t = r.clock.t.Add(5 * time.Second)
	r.poll(tor("A", false))
	r.clock.t = r.clock.t.Add(20 * time.Second)
	r.poll(tor("A", false))
	if read() != strconv.FormatInt(start, 10) {
		t.Fatalf("written too soon: %q", read())
	}
	r.clock.t = r.clock.t.Add(5 * time.Second)
	r.poll(tor("A", false))
	if read() != strconv.FormatInt(r.clock.t.Unix(), 10) {
		t.Fatalf("not written at 30 s: %q", read())
	}
}

func TestFailedPollKeepsTorrentsAndReportsOnlyTheEdges(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", false))
	okAt := r.s.Snapshot().LastOKAt
	ch, cancel := r.s.Subscribe()
	defer cancel()

	r.clock.t = r.clock.t.Add(time.Minute)
	r.l.fail()
	r.s.Poll(context.Background())
	ev := next(t, ch)
	if ev.RtOK || ev.LastOKAt != okAt || len(ev.Upsert) != 0 {
		t.Fatalf("down event %+v", ev)
	}
	r.s.Poll(context.Background()) // still failing
	none(t, ch)
	snap := r.s.Snapshot()
	if snap.RtOK || len(snap.Torrents) != 1 {
		t.Fatalf("snapshot %+v", snap)
	}

	r.poll(tor("A", false))
	ev = next(t, ch)
	if !ev.RtOK || ev.LastOKAt != r.clock.t.Unix() || len(ev.Upsert) != 0 || len(ev.Remove) != 0 {
		t.Fatalf("up event %+v", ev)
	}
	if k := r.kinds(); len(k) != 2 || k[0] != "rtorrent_down" || k[1] != "rtorrent_up" {
		t.Fatalf("activity %v", k)
	}
}

func TestEmptyListIsSuspectUntilThreePollsAgree(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", false), tor("B", true))
	ch, cancel := r.s.Subscribe()
	defer cancel()
	before := r.s.Snapshot()
	for i := 0; i < 2; i++ {
		r.poll()
		none(t, ch)
		snap := r.s.Snapshot()
		if !snap.RtOK || snap.Rev != before.Rev || len(snap.Torrents) != 2 || snap.LastOKAt != before.LastOKAt {
			t.Fatalf("poll %d changed the snapshot: %+v", i, snap)
		}
	}
	r.poll()
	ev := next(t, ch)
	if len(ev.Remove) != 2 || ev.Totals.Count != 0 {
		t.Fatalf("event %+v", ev)
	}
}

func TestHalfTheListIsSuspectOnlyAboveTwenty(t *testing.T) {
	r := newRig(t)
	all := many(21)
	r.poll(all...)
	r.poll(all[:10]...) // 10 < 21/2 = 10 is false: accepted at once
	if n := len(r.s.Snapshot().Torrents); n != 10 {
		t.Fatalf("21 -> 10 should be accepted, have %d", n)
	}

	r = newRig(t)
	r.poll(all...)
	r.poll(all[:9]...) // 9 < 10: suspect
	if n := len(r.s.Snapshot().Torrents); n != 21 {
		t.Fatalf("21 -> 9 should wait, have %d", n)
	}

	r = newRig(t)
	twenty := many(20)
	r.poll(twenty...)
	r.poll(twenty[:3]...) // previous count not over 20: accepted
	if n := len(r.s.Snapshot().Torrents); n != 3 {
		t.Fatalf("20 -> 3 should be accepted, have %d", n)
	}
}

func TestANormalPollResetsTheSuspectCount(t *testing.T) {
	r := newRig(t)
	all := many(30)
	r.poll(all...)
	r.poll()
	r.poll()
	r.poll(all...) // normal: resets
	r.poll()
	r.poll()
	if n := len(r.s.Snapshot().Torrents); n != 30 {
		t.Fatalf("list dropped to %d after 2+2 suspect polls", n)
	}
	r.poll()
	if n := len(r.s.Snapshot().Torrents); n != 0 {
		t.Fatalf("third in a row should be accepted, have %d", n)
	}
}

func TestSuspectPollsEveryoneAgreeOnTheSmallerList(t *testing.T) {
	r := newRig(t)
	all := many(40)
	r.poll(all...)
	small := all[:5]
	r.poll(small...)
	r.poll(small...)
	if len(r.s.Snapshot().Torrents) != 40 {
		t.Fatal("accepted too early")
	}
	ch, cancel := r.s.Subscribe()
	defer cancel()
	r.poll(small...)
	ev := next(t, ch)
	if len(ev.Remove) != 35 {
		t.Fatalf("removed %d", len(ev.Remove))
	}
}

func TestTorrentsThatReappearAreNotFinishedOrAdded(t *testing.T) {
	r := newRig(t)
	var got []string
	r.s.OnFinished(func(tt client.Torrent) { got = append(got, tt.Hash) })
	r.poll(tor("A", false), tor("B", true))
	ch, cancel := r.s.Subscribe()
	defer cancel()
	r.poll()
	r.poll()
	r.poll(tor("A", false), tor("B", true))
	none(t, ch) // nothing changed from the store's point of view
	if len(got) != 0 {
		t.Fatalf("finished %v", got)
	}
	// It kept its memory: complete now, so it did finish, once.
	r.poll(tor("A", true), tor("B", true))
	if len(got) != 1 || got[0] != "A" {
		t.Fatalf("finished %v", got)
	}
}

func TestARemovedThenReAddedCompleteTorrentIsNotFinished(t *testing.T) {
	r := newRig(t)
	var n int
	r.s.OnFinished(func(client.Torrent) { n++ })
	r.poll(tor("A", false), tor("B", false))
	r.poll(tor("B", false)) // A removed, accepted at once
	r.poll(tor("A", true), tor("B", false))
	if n != 0 {
		t.Fatalf("finished %d", n)
	}
}

func TestSuspectPollEndsAnOutage(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", false))
	r.l.fail()
	r.s.Poll(context.Background())
	r.poll()
	snap := r.s.Snapshot()
	if !snap.RtOK || len(snap.Torrents) != 1 {
		t.Fatalf("snapshot %+v", snap)
	}
	if k := r.kinds(); len(k) != 2 || k[1] != "rtorrent_up" {
		t.Fatalf("activity %v", k)
	}
}

func TestMovingOverridesStatusUntilCleared(t *testing.T) {
	r := newRig(t)
	a := tor("A", true)
	r.poll(a, tor("B", true))
	ch, cancel := r.s.Subscribe()
	defer cancel()

	r.s.SetMoving("A", true)
	ev := next(t, ch)
	if len(ev.Upsert) != 1 || ev.Upsert[0].Hash != "A" || ev.Upsert[0].Status != client.StatusMoving {
		t.Fatalf("event %+v", ev)
	}
	if ev.Totals.Seeding != 1 || ev.Totals.Count != 2 {
		t.Fatalf("totals %+v", ev.Totals)
	}
	if got, _ := r.s.Get("A"); got.Status != client.StatusMoving {
		t.Fatalf("get %s", got.Status)
	}

	a.UpRate = 9
	r.poll(a, tor("B", true))
	ev = next(t, ch)
	if ev.Upsert[0].Status != client.StatusMoving {
		t.Fatalf("poll lost the override: %+v", ev.Upsert[0])
	}
	for _, tt := range r.s.Snapshot().Torrents {
		if tt.Hash == "A" && tt.Status != client.StatusMoving {
			t.Fatalf("snapshot %s", tt.Status)
		}
	}

	r.s.SetMoving("A", false)
	ev = next(t, ch)
	if ev.Upsert[0].Status != client.StatusSeeding || ev.Totals.Seeding != 2 {
		t.Fatalf("clear event %+v", ev)
	}
}

func TestTotalsCountEachStatus(t *testing.T) {
	r := newRig(t)
	dl, seed := tor("D", false), tor("S", true)
	st := tor("T", false)
	st.Active = false
	er := tor("E", false)
	er.Message = "boom"
	ck := tor("C", false)
	ck.Hashing = true
	for _, p := range []*client.Torrent{&dl, &seed, &st, &er, &ck} {
		p.Status = rt.DeriveStatus(*p)
		p.DownRate, p.UpRate = 3, 2
	}
	r.poll(dl, seed, st, er, ck)
	want := Totals{Count: 5, Downloading: 1, Seeding: 1, Stopped: 1, Errors: 1, UpRate: 10, DownRate: 15}
	if got := r.s.Snapshot().Totals; got != want {
		t.Fatalf("totals %+v, want %+v", got, want)
	}
}

func TestSnapshotIsSortedAndYoursToKeep(t *testing.T) {
	r := newRig(t)
	a, b, c := tor("A", true), tor("B", true), tor("C", true)
	a.Added, b.Added, c.Added = 10, 30, 30
	r.poll(a, b, c)
	snap := r.s.Snapshot()
	order := snap.Torrents[0].Hash + snap.Torrents[1].Hash + snap.Torrents[2].Hash
	if order != "BCA" {
		t.Fatalf("order %s", order)
	}
	snap.Torrents[0].Name = "scribbled"
	if got, _ := r.s.Get("B"); got.Name == "scribbled" {
		t.Fatal("snapshot shares memory with the store")
	}
}

func TestSlowSubscriberIsDroppedAndNeverBlocksThePoller(t *testing.T) {
	r := newRig(t)
	slow, cancelSlow := r.s.Subscribe()
	fast, cancelFast := r.s.Subscribe()
	defer cancelFast()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < subscriberBuffer+3; i++ {
			a := tor("A", false)
			a.UpRate = int64(i)
			r.poll(a)
			next(t, fast)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("poller blocked")
	}
	n := 0
	for range slow { // drains the buffer, then sees the close
		n++
	}
	if n != subscriberBuffer {
		t.Fatalf("slow subscriber got %d events", n)
	}
	cancelSlow() // after the store closed it: no panic
	cancelSlow()
}

func TestFinishedCallbacksRunInOrderOutsideTheLockAndPanicsAreRecovered(t *testing.T) {
	r := newRig(t)
	var order []string
	r.s.OnFinished(func(client.Torrent) { order = append(order, "first"); panic("boom") })
	r.s.OnFinished(func(tt client.Torrent) {
		order = append(order, "second")
		r.s.Snapshot() // would deadlock if the lock were held
		r.s.SetMoving(tt.Hash, true)
	})
	r.poll(tor("A", false))
	r.poll(tor("A", true))
	if len(order) != 2 || order[0] != "first" || order[1] != "second" {
		t.Fatalf("order %v", order)
	}
	if got, _ := r.s.Get("A"); got.Status != client.StatusMoving {
		t.Fatal("second callback's SetMoving did not apply")
	}
}

func TestRunPollsAtOnceThenOnTheTickerAndStopsWithTheContext(t *testing.T) {
	r := newRig(t)
	r.l.push([]client.Torrent{tor("A", false)})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.s.Run(ctx, 10*time.Millisecond); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for len(r.s.Snapshot().Torrents) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(r.s.Snapshot().Torrents) != 1 {
		t.Fatal("no poll")
	}
	r.l.push([]client.Torrent{tor("A", false), tor("B", false)})
	for len(r.s.Snapshot().Torrents) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(r.s.Snapshot().Torrents) != 2 {
		t.Fatal("ticker did not poll")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
}

type blockingLister struct {
	mu          sync.Mutex
	inFlight    int
	maxInFlight int
	release     chan struct{}
}

func (b *blockingLister) List(context.Context) ([]client.Torrent, error) {
	b.mu.Lock()
	b.inFlight++
	b.maxInFlight = max(b.maxInFlight, b.inFlight)
	b.mu.Unlock()
	<-b.release
	b.mu.Lock()
	b.inFlight--
	b.mu.Unlock()
	return nil, nil
}

func TestPollsNeverOverlap(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	bl := &blockingLister{release: make(chan struct{})}
	s := New(bl, d, time.Now)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.Poll(context.Background()) }()
	}
	time.Sleep(50 * time.Millisecond)
	close(bl.release)
	wg.Wait()
	if bl.maxInFlight != 1 {
		t.Fatalf("%d polls ran at once", bl.maxInFlight)
	}
}

func TestStallFlipsRtOKAndTheNextGoodPollFlipsItBack(t *testing.T) {
	srv := fake.New(t)
	network, addr := srv.Addr()
	client := rt.New(&scgi.Transport{Network: network, Address: addr, Timeout: 100 * time.Millisecond})
	srv.Add(fake.T{Hash: "AAA", Name: "a", Directory: "/d"})
	srv.Add(fake.T{Hash: "BBB", Name: "b", Directory: "/d", Complete: true, Active: true})
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := New(client, d, time.Now)
	ctx := context.Background()

	s.Poll(ctx)
	before := s.Snapshot()
	if !before.RtOK || len(before.Torrents) != 2 {
		t.Fatalf("first poll %+v", before)
	}
	srv.Stall(400 * time.Millisecond)
	s.Poll(ctx)
	during := s.Snapshot()
	if during.RtOK || len(during.Torrents) != 2 {
		t.Fatalf("during stall %+v", during)
	}
	time.Sleep(450 * time.Millisecond)
	s.Poll(ctx)
	after := s.Snapshot()
	if !after.RtOK || len(after.Torrents) != 2 {
		t.Fatalf("after stall %+v", after)
	}
	for i := range before.Torrents {
		if before.Torrents[i] != after.Torrents[i] {
			t.Fatalf("torrent changed: %+v vs %+v", before.Torrents[i], after.Torrents[i])
		}
	}
	acts, _ := d.ListActivity(0, 10, nil)
	if len(acts) != 2 {
		t.Fatalf("activity %+v", acts)
	}
}

func BenchmarkPoll6000(b *testing.B) {
	d, err := db.Open(filepath.Join(b.TempDir(), "agos.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer d.Close()
	base := many(6000)
	variants := [2][]client.Torrent{append([]client.Torrent(nil), base...), append([]client.Torrent(nil), base...)}
	for i := 0; i < 50; i++ {
		variants[1][i*100].UpRate = 1234
	}
	l := &scripted{}
	s := New(l, d, time.Now)
	l.push(variants[0])
	s.Poll(context.Background())
	ch, cancel := s.Subscribe()
	defer cancel()
	go func() {
		for range ch {
		}
	}()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.mu.Lock()
		l.queue = append(l.queue, result{list: variants[(i+1)%2]})
		l.mu.Unlock()
		s.Poll(context.Background())
	}
}

func TestSetMovingForAnUnknownTorrentLeavesNoMark(t *testing.T) {
	r := newRig(t)
	ch, cancel := r.s.Subscribe()
	defer cancel()
	r.s.SetMoving("GONE", true)
	none(t, ch)
	// The torrent shows up later: it must not arrive already "moving".
	r.poll(tor("GONE", true))
	if got, _ := r.s.Get("GONE"); got.Status == client.StatusMoving {
		t.Fatalf("a mark set before the torrent existed survived: %s", got.Status)
	}
}

func TestARemovedTorrentLosesItsMovingMark(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", true), tor("B", true))
	r.s.SetMoving("A", true)
	r.poll(tor("B", true))
	r.poll(tor("A", true), tor("B", true))
	if got, _ := r.s.Get("A"); got.Status == client.StatusMoving {
		t.Fatal("a torrent that was removed and re-added is still marked moving")
	}
}
