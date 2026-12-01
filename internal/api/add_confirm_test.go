package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt/fake"
)

// finalUpdate runs post and returns the add action's last update.
func finalUpdate(e *env, post func()) queue.Update {
	e.t.Helper()
	ch, cancel := e.queue.Subscribe()
	defer cancel()
	post()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case u := <-ch:
			if u.Kind == "add" && (u.State == queue.StateDone || u.State == queue.StateFailed) {
				return u
			}
		case <-timeout:
			e.t.Fatal("the add action never finished")
		}
	}
}

func quickSettle(t *testing.T) {
	old := adder.LoadSettle
	adder.LoadSettle = 150 * time.Millisecond
	t.Cleanup(func() { adder.LoadSettle = old })
}

// 0.15.5 answers a load of a file with no tracker with OK and never lists the
// torrent. Agos must not call it added.
func TestATorrentRtorrentDropsIsNotAdded(t *testing.T) {
	quickSettle(t)
	e := newEnvFake(t, []fake.Option{fake.WithDropTrackerlessLoads()})
	e.signIn()
	data, hash := makeTorrentNoTracker("No Tracker", 20)
	u := finalUpdate(e, func() { e.postAdd(file("n.torrent", data)) })
	if u.State != queue.StateFailed {
		t.Fatalf("%+v", u)
	}
	want := "rtorrent didn't keep this torrent. It has no tracker, and this version of rtorrent drops such torrents."
	if u.Error != want {
		t.Errorf("error = %q, want %q", u.Error, want)
	}
	if was, _ := e.db.WasAdded(hash); was {
		t.Error("the torrent was marked as added")
	}
	if a, _ := e.db.ListActivity(0, 10, []string{"added"}); len(a) != 0 {
		t.Errorf("an added activity was written: %+v", a)
	}
}

// 0.15.5 drops a magnet that names no tracker the same way (found by the
// contract test), so it gets the same sentence; one with tr= does not.
func TestAMagnetWithNoTrackerRtorrentDropsGetsTheTrackerSentence(t *testing.T) {
	quickSettle(t)
	e := newEnvFake(t, []fake.Option{fake.WithDropTrackerlessLoads()})
	e.signIn()
	hash := strings.Repeat("ab", 20)
	bare := "magnet:?xt=urn:btih:" + hash + "&dn=Bare"
	u := finalUpdate(e, func() { e.postAdd(field("links", bare)) })
	want := "rtorrent didn't keep this torrent. It has no tracker, and this version of rtorrent drops such torrents."
	if u.State != queue.StateFailed || u.Error != want {
		t.Errorf("trackerless magnet: %+v", u)
	}
	withTr := "magnet:?xt=urn:btih:" + strings.Repeat("cd", 20) + "&dn=Tr&tr=http%3A%2F%2Ft.x%2Fa"
	u = finalUpdate(e, func() { e.postAdd(field("links", withTr)) })
	if u.State != queue.StateDone {
		t.Errorf("magnet with a tracker: %+v", u)
	}
}

func TestADroppedTorrentWithATrackerGetsTheShortReason(t *testing.T) {
	quickSettle(t)
	e := newEnvFake(t, []fake.Option{fake.WithDroppedLoads()})
	e.signIn()
	data, _ := makeTorrent("Dropped", 20)
	u := finalUpdate(e, func() { e.postAdd(file("d.torrent", data)) })
	if u.State != queue.StateFailed || u.Error != "rtorrent didn't keep this torrent." {
		t.Errorf("%+v", u)
	}
}

// A load whose extra commands failed leaves the torrent there without its
// mark and label: Agos sets them and carries on.
func TestAMissingMarkAndLabelAreSetAfterTheLoad(t *testing.T) {
	e := newEnvFake(t, []fake.Option{fake.WithIgnoredLoadExtras()})
	e.signIn()
	data, hash := makeTorrent("Bare", 20)
	u := finalUpdate(e, func() { e.postAdd(file("b.torrent", data), field("label", "TV Shows")) })
	if u.State != queue.StateDone {
		t.Fatalf("%+v", u)
	}
	got, ok := e.fake.Torrent(hash)
	if !ok || got.Custom["agos"] != "1" || got.Custom["1"] != "TV Shows" || got.Custom["addtime"] == "" {
		t.Errorf("%+v", got)
	}
	if was, _ := e.db.WasAdded(hash); !was {
		t.Error("not marked as added")
	}
}

// A retry after a lost reply must not load the torrent twice.
func TestARetryDoesNotLoadTwice(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	data, hash := makeTorrent("Twice", 20)
	e.fake.Add(fake.T{Hash: hash, Name: "Twice", Custom: map[string]string{"agos": "1"}, Active: true})
	// Not in Store yet, so the add is accepted and queued.
	u := finalUpdate(e, func() { e.postAdd(file("t.torrent", data)) })
	if u.State != queue.StateDone {
		t.Fatalf("%+v", u)
	}
	if n := len(e.fake.Loads()); n != 0 {
		t.Errorf("%d loads, want 0: the torrent was already in rtorrent", n)
	}
}

// 0.16.28 caps the limit at 64 MiB. The person gets the plain reason, never
// rtorrent's own words.
func TestALimitRtorrentRefusesIsTooLarge(t *testing.T) {
	e := newEnvFake(t, []fake.Option{fake.WithXMLLimitCap(2 << 20)}, slowClient)
	e.signIn()
	data, hash := makeTorrent("Huge", 3<<20) // needs a limit of about 4 MB
	u := finalUpdate(e, func() { e.postAdd(file("h.torrent", data)) })
	if u.State != queue.StateFailed || u.Error != tooLarge {
		t.Errorf("%+v", u)
	}
	if strings.Contains(u.Error, "SCGI") || strings.Contains(u.Error, "xmlrpc") {
		t.Errorf("rtorrent's own text leaked: %q", u.Error)
	}
	if len(e.fake.Loads()) != 0 {
		t.Error("a load was sent")
	}
	if was, _ := e.db.WasAdded(hash); was {
		t.Error("marked as added")
	}
}

// rtorrent refusing the raise, whatever it says, is the plain reason.
func TestARefusedRaiseIsTooLarge(t *testing.T) {
	e := newEnv(t, slowClient)
	e.signIn()
	e.fake.Fail("network.xmlrpc.size_limit.set", "no")
	data, _ := makeTorrent("Over", 1<<20) // over the fake's 512 KB default
	u := finalUpdate(e, func() { e.postAdd(file("o.torrent", data)) })
	if u.State != queue.StateFailed || u.Error != tooLarge {
		t.Errorf("%+v", u)
	}
}

// A torrent another client (ruTorrent, autodl) added with the same hash after
// the request was accepted is left exactly as it is: nothing is written to it,
// and Agos does not record an add.
func TestAForeignTorrentWithTheSameHashIsLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	data, hash := makeTorrent("Foreign", 20)
	foreign := fake.T{Hash: hash, Name: "Foreign", Custom: map[string]string{"1": "theirs", "other": "x"}, Active: true}
	// The request is accepted while rtorrent does not have it...
	hold := make(chan struct{})
	e.queue.Enqueue(queue.Action{Kind: "hold", Label: "hold", Do: func(ctx context.Context) error { <-hold; return nil }})
	u := finalUpdate(e, func() {
		e.postAdd(file("f.torrent", data), field("label", "mine"))
		// ...and the other client adds it before the action runs.
		e.fake.Add(foreign)
		close(hold)
	})
	if u.State != queue.StateDone || u.Error != adder.AlreadyHereText(e.client) {
		t.Fatalf("%+v", u)
	}
	got, _ := e.fake.Torrent(hash)
	if got.Custom["1"] != "theirs" || got.Custom["other"] != "x" || got.Custom["agos"] != "" || got.Custom["addtime"] != "" || len(got.Custom) != 2 {
		t.Errorf("the other client's torrent was changed: %+v", got.Custom)
	}
	if n := len(e.fake.Loads()); n != 0 {
		t.Errorf("%d loads", n)
	}
	if was, _ := e.db.WasAdded(hash); was {
		t.Error("recorded as added by Agos")
	}
	if a, _ := e.db.ListActivity(0, 10, []string{"added"}); len(a) != 0 {
		t.Errorf("an added activity was written: %+v", a)
	}
}
