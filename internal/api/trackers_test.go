package api

import (
	"strings"
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

func withTrackers(e *env) {
	x := torrent("H1", "Show.S01")
	x.TrackerList = []fake.Tracker{{URL: "http://one/announce", Enabled: true}, {URL: "http://two/announce", Enabled: true}}
	e.add(x)
}

func TestAnnounceAsksTheTrackersThroughTheQueue(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withTrackers(e)
	r, ups := e.postAction(map[string]any{"kind": "announce", "hashes": []string{"H1"}})
	if r.status != 202 || len(ups) != 1 || ups[0].Error != "" {
		t.Fatalf("announce: %d %s %+v", r.status, r.body, ups)
	}
	if x, _ := e.fake.Torrent("H1"); x.Announces != 1 {
		t.Errorf("rtorrent was asked to announce %d times, want 1", x.Announces)
	}
}

func TestSwitchingATrackerOffAndOn(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withTrackers(e)
	var list []map[string]any
	r := e.do("PUT", "/api/torrents/H1/trackers/1", map[string]any{"url": "http://two/announce", "enabled": false})
	r.json(t, &list)
	if r.status != 200 || len(list) != 2 || list[0]["enabled"] != true || list[1]["enabled"] != false {
		t.Fatalf("off: %d %s", r.status, r.body)
	}
	r = e.do("PUT", "/api/torrents/H1/trackers/1", map[string]any{"url": "http://two/announce", "enabled": true})
	r.json(t, &list)
	if r.status != 200 || list[1]["enabled"] != true {
		t.Fatalf("on: %d %s", r.status, r.body)
	}
}

func TestATrackerThatMovedIsNotSwitched(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withTrackers(e)
	for _, c := range []struct {
		index string
		body  map[string]any
		want  int
	}{
		{"0", map[string]any{"url": "http://two/announce", "enabled": false}, 409}, // another tracker sits there now
		{"7", map[string]any{"url": "http://two/announce", "enabled": false}, 409},
		{"x", map[string]any{"url": "http://two/announce", "enabled": false}, 409},
		{"-1", map[string]any{"url": "http://two/announce", "enabled": false}, 409},
		{"1", map[string]any{"url": "http://two/announce"}, 400}, // on or off not said
	} {
		r := e.do("PUT", "/api/torrents/H1/trackers/"+c.index, c.body)
		if r.status != c.want || r.errText(t) == "" {
			t.Errorf("index %s: %d %s, want %d", c.index, r.status, r.body, c.want)
		}
	}
	x, _ := e.fake.Torrent("H1")
	for _, tr := range x.TrackerList {
		if !tr.Enabled {
			t.Errorf("%s was switched off", tr.URL)
		}
	}
}

func TestAddingATracker(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withTrackers(e)
	var list []map[string]any
	r := e.do("POST", "/api/torrents/H1/trackers", map[string]any{"url": "  udp://three:6969/announce  "})
	r.json(t, &list)
	if r.status != 200 || len(list) != 3 || list[2]["url"] != "udp://three:6969/announce" || list[2]["enabled"] != true {
		t.Fatalf("add: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/api/torrents/H1/trackers", map[string]any{"url": "udp://three:6969/announce"}); r.status != 409 {
		t.Errorf("adding it twice: %d %s", r.status, r.body)
	}
}

func TestATrackerAddressMustBeOne(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withTrackers(e)
	for _, u := range []string{"", "   ", "tracker.example/announce", "ftp://tracker.example/a", "http://", "http://a b/announce",
		"http://t/\nannounce", "javascript:alert(1)", "http://t/" + strings.Repeat("a", 2100)} {
		r := e.do("POST", "/api/torrents/H1/trackers", map[string]any{"url": u})
		if r.status != 400 || r.errText(t) == "" {
			t.Errorf("%.40q: %d %s", u, r.status, r.body)
		}
	}
	if x, _ := e.fake.Torrent("H1"); len(x.TrackerList) != 2 {
		t.Errorf("a bad address was added: %+v", x.TrackerList)
	}
}

func TestTrackerChangesNeedATorrentASessionAndTheHeader(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withTrackers(e)
	body := map[string]any{"url": "http://new/announce"}
	if r := e.do("POST", "/api/torrents/GHOST/trackers", body); r.status != 404 {
		t.Errorf("unknown torrent: %d", r.status)
	}
	if r := e.do("POST", "/api/torrents/H1/trackers", body, anon()); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
	if r := e.do("POST", "/api/torrents/H1/trackers", body, noCSRF()); r.status != 403 {
		t.Errorf("no X-Agos header: %d", r.status)
	}
	if x, _ := e.fake.Torrent("H1"); len(x.TrackerList) != 2 {
		t.Errorf("a refused request changed the list: %+v", x.TrackerList)
	}
}

func TestATrackerChangeTimesOutWithA503(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withTrackers(e)
	e.fake.Stall(3_000_000_000)
	r := e.do("POST", "/api/torrents/H1/trackers", map[string]any{"url": "http://new/announce"})
	if r.status != 503 || r.errText(t) == "" {
		t.Errorf("%d %s", r.status, r.body)
	}
}
