package rt

import (
	"reflect"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt/fake"
)

func TestFilesPeersTrackers(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{
		Hash:    "H1",
		Message: "Tracker: [Timeout]",
		FileList: []fake.File{
			{Path: "Show/e01.mkv", Size: 5000, Done: 2500, Priority: 1},
			{Path: "Show/e02.mkv", Size: 700, Done: 700, Priority: 0},
		},
		PeerList: []fake.Peer{
			{Address: "10.0.0.1", Client: "qBittorrent 4.6", DownRate: 100, UpRate: 20, Progress: 73, Encrypted: true, Incoming: true},
		},
		TrackerList: []fake.Tracker{
			{URL: "https://a.example/announce", Enabled: true, Seeders: 11, Leechers: 3, LastAnnounce: 1700000100},
			{URL: "https://b.example/announce", Enabled: false, Seeders: 1, Leechers: 2, LastAnnounce: 1700000900},
			{URL: "https://c.example/announce", Enabled: true, Seeders: 5, Leechers: 6, LastAnnounce: 1700000500},
		},
	})

	files, err := c.Files(bg, "H1")
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := []client.File{
		{Path: "Show/e01.mkv", Size: 5000, Done: 2500, Priority: 1},
		{Path: "Show/e02.mkv", Size: 700, Done: 700, Priority: 0},
	}
	if !reflect.DeepEqual(files, wantFiles) {
		t.Errorf("files = %+v", files)
	}

	peers, err := c.Peers(bg, "H1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []client.Peer{{Address: "10.0.0.1", Client: "qBittorrent 4.6", DownRate: 100, UpRate: 20, Progress: 73, Encrypted: true, Incoming: true}}; !reflect.DeepEqual(peers, want) {
		t.Errorf("peers = %+v", peers)
	}

	trs, err := c.Trackers(bg, "H1")
	if err != nil {
		t.Fatal(err)
	}
	// The torrent's message belongs to the enabled tracker contacted last.
	want := []client.Tracker{
		{URL: "https://a.example/announce", Enabled: true, Seeders: 11, Leechers: 3, LastAnnounce: 1700000100, Message: ""},
		{URL: "https://b.example/announce", Enabled: false, Seeders: 1, Leechers: 2, LastAnnounce: 1700000900, Message: ""},
		{URL: "https://c.example/announce", Enabled: true, Seeders: 5, Leechers: 6, LastAnnounce: 1700000500, Message: "Tracker: [Timeout]"},
	}
	if !reflect.DeepEqual(trs, want) {
		t.Errorf("trackers = %+v", trs)
	}

	// Each query is hash, empty pattern, then field commands.
	for _, call := range srv.CallLog() {
		if len(call.Args) < 3 || call.Args[0] != "H1" || call.Args[1] != "" {
			if call.Method != "d.message" {
				t.Errorf("%s args = %v", call.Method, call.Args)
			}
		}
	}
}

func TestDetailOfAnEmptyTorrentIsEmptyNotNil(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1"})
	f, err := c.Files(bg, "H1")
	if err != nil || f == nil || len(f) != 0 {
		t.Errorf("files = %#v, %v", f, err)
	}
	if _, err := c.Peers(bg, "NOPE"); err == nil {
		t.Error("unknown hash should fault")
	}
}
