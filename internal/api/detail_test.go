package api

import (
	"strings"
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

func TestDetailEndpoints(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	x := torrent("H1", "Show.S01")
	x.FileList = []fake.File{{Path: "a.mkv", Size: 10, Done: 5, Priority: 1}}
	x.PeerList = []fake.Peer{{Address: "1.2.3.4", Client: "qB", DownRate: 7, UpRate: 8, Progress: 50, Encrypted: true}}
	x.TrackerList = []fake.Tracker{{URL: "http://t/announce", Enabled: true, Seeders: 3, Leechers: 2, LastAnnounce: 99}}
	e.add(x)

	var files []map[string]any
	r := e.do("GET", "/api/torrents/H1/files", nil)
	r.json(t, &files)
	if r.status != 200 || len(files) != 1 || files[0]["path"] != "a.mkv" || files[0]["size"] != float64(10) ||
		files[0]["done"] != float64(5) || files[0]["priority"] != float64(1) {
		t.Errorf("files: %d %s", r.status, r.body)
	}
	var peers []map[string]any
	r = e.do("GET", "/api/torrents/H1/peers", nil)
	r.json(t, &peers)
	if len(peers) != 1 || peers[0]["address"] != "1.2.3.4" || peers[0]["downRate"] != float64(7) || peers[0]["progress"] != float64(50) ||
		peers[0]["encrypted"] != true || peers[0]["incoming"] != false {
		t.Errorf("peers: %d %s", r.status, r.body)
	}
	var trackers []map[string]any
	r = e.do("GET", "/api/torrents/H1/trackers", nil)
	r.json(t, &trackers)
	if len(trackers) != 1 || trackers[0]["url"] != "http://t/announce" || trackers[0]["lastAnnounce"] != float64(99) || trackers[0]["enabled"] != true {
		t.Errorf("trackers: %d %s", r.status, r.body)
	}
}

func TestDetailEmptyListsAreArrays(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	for _, k := range []string{"files", "peers", "trackers"} {
		if r := e.do("GET", "/api/torrents/H1/"+k, nil); strings.TrimSpace(string(r.body)) != "[]" {
			t.Errorf("%s: %s", k, r.body)
		}
	}
}

func TestDetailUnknownTorrentIsNotFoundWithoutAskingRtorrent(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, k := range []string{"files", "peers", "trackers"} {
		r := e.do("GET", "/api/torrents/GHOST/"+k, nil)
		if r.status != 404 || r.errText(t) == "" {
			t.Errorf("%s: %d %s", k, r.status, r.body)
		}
	}
	for _, m := range e.fake.Calls() {
		if strings.HasSuffix(m, "multicall") {
			t.Errorf("rtorrent was asked: %s", m)
		}
	}
}

func TestDetailTimesOutWithA503(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	e.fake.Stall(3_000_000_000)
	for _, k := range []string{"files", "peers", "trackers"} {
		r := e.do("GET", "/api/torrents/H1/"+k, nil)
		if r.status != 503 || r.errText(t) != "rtorrent hasn't answered" {
			t.Errorf("%s: %d %s", k, r.status, r.body)
		}
	}
}

func TestDetailOtherFailuresAre502(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	e.fake.Fail("f.multicall", "boom")
	r := e.do("GET", "/api/torrents/H1/files", nil)
	if r.status != 502 || r.errText(t) == "" || strings.Contains(r.errText(t), "boom") {
		// The fault text stays in the log, not in the reply.
		t.Errorf("%d %s", r.status, r.body)
	}
}
