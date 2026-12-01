package qbit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit/fake"
)

func TestFilesAreReadWithDoneAndPath(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetFiles(hUp, []fake.File{
		{Index: 0, Name: "S/a.mkv", Size: 1000, Progress: 0.5, Priority: 1},
		{Index: 1, Name: "S/b.mkv", Size: 400, Progress: 1, Priority: 0},
	})
	got, err := c.Files(context.Background(), hUp)
	if err != nil {
		t.Fatal(err)
	}
	if f := one(t, srv, "torrents/files").Form; f.Get("hash") != strings.ToLower(hUp) {
		t.Errorf("form %v", f)
	}
	want := []client.File{{Path: "S/a.mkv", Size: 1000, Done: 500, Priority: 1}, {Path: "S/b.mkv", Size: 400, Done: 400, Priority: 0}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v", got)
	}
}

func TestFilePrioritiesMap(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetFiles(hUp, []fake.File{
		{Index: 0, Name: "a", Size: 1, Priority: 0}, {Index: 1, Name: "b", Size: 1, Priority: 1},
		{Index: 2, Name: "c", Size: 1, Priority: 6}, {Index: 3, Name: "d", Size: 1, Priority: 7},
	})
	got, err := c.Files(context.Background(), hUp)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{0, 1, 2, 2} {
		if got[i].Priority != want {
			t.Errorf("file %d: priority %d, want %d", i, got[i].Priority, want)
		}
	}
	if err := c.SetFilePriorities(context.Background(), hUp, []int{1, 3}, client.PriorityHigh); err != nil {
		t.Fatal(err)
	}
	f := one(t, srv, "torrents/filePrio").Form
	if f.Get("hash") != strings.ToLower(hUp) || f.Get("id") != "1|3" || f.Get("priority") != "6" {
		t.Errorf("filePrio form %v", f)
	}
	if fs := srv.Files(hUp); fs[1].Priority != 6 || fs[3].Priority != 6 || fs[0].Priority != 0 {
		t.Errorf("server files %+v", fs)
	}
}

func TestSetFilePrioritiesNormalAndSkip(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetFiles(hUp, []fake.File{{Name: "a", Size: 1, Priority: 6}})
	for _, p := range []struct {
		in   int
		want string
	}{{client.PrioritySkip, "0"}, {client.PriorityNormal, "1"}} {
		if err := c.SetFilePriorities(context.Background(), hUp, []int{0}, p.in); err != nil {
			t.Fatal(err)
		}
		calls := callsTo(srv, "torrents/filePrio")
		if got := calls[len(calls)-1].Form.Get("priority"); got != p.want {
			t.Errorf("priority %d sent %q, want %q", p.in, got, p.want)
		}
	}
	if err := c.SetFilePriorities(context.Background(), hUp, []int{0}, 5); err == nil {
		t.Error("priority 5 accepted")
	}
}

func TestSetAllFilePrioritiesNamesEveryFile(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetFiles(hUp, []fake.File{{Name: "a", Size: 1}, {Name: "b", Size: 1}, {Name: "c", Size: 1}})
	if err := c.SetAllFilePriorities(context.Background(), hUp, client.PrioritySkip); err != nil {
		t.Fatal(err)
	}
	f := one(t, srv, "torrents/filePrio").Form
	if f.Get("id") != "0|1|2" || f.Get("priority") != "0" {
		t.Errorf("form %v", f)
	}
}

func TestSetAllFilePrioritiesWithNoFilesSendsNothing(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.SetAllFilePriorities(context.Background(), hUp, 1); err != nil {
		t.Fatal(err)
	}
	if n := len(callsTo(srv, "torrents/filePrio")); n != 0 {
		t.Errorf("%d filePrio calls", n)
	}
}

func TestFilesOfAnUnknownHashIsNotFound(t *testing.T) {
	c, _ := rigAt(t, "2.11.2")
	if _, err := c.Files(context.Background(), strings.Repeat("0", 40)); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestPeersAreMapped(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetPeers(hUp, map[string]fake.Peer{
		"10.0.0.2:6881":  {Client: "qBittorrent/5", DlSpeed: 10, UpSpeed: 20, Progress: 0.456, Flags: "D E I"},
		"10.0.0.1:51413": {Client: "Other", Progress: 1, Flags: "U"},
	})
	got, err := c.Peers(context.Background(), hUp)
	if err != nil {
		t.Fatal(err)
	}
	f := one(t, srv, "sync/torrentPeers")
	if f.Form.Get("hash") != strings.ToLower(hUp) || f.Form.Get("rid") != "0" {
		t.Errorf("form %v", f.Form)
	}
	want := []client.Peer{
		{Address: "10.0.0.1:51413", Client: "Other", Progress: 100},
		{Address: "10.0.0.2:6881", Client: "qBittorrent/5", DownRate: 10, UpRate: 20, Progress: 46, Encrypted: true, Incoming: true},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v", got)
	}
}

func TestPeersOfAnUnknownHashIsNotFound(t *testing.T) {
	c, _ := rigAt(t, "2.11.2")
	if _, err := c.Peers(context.Background(), strings.Repeat("0", 40)); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestTrackersDropTheDhtPexLsdRows(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetTrackers(hUp, []fake.Tracker{
		{URL: "** [DHT] **", Status: 2}, {URL: "** [PeX] **", Status: 2}, {URL: "** [LSD] **", Status: 2},
		{URL: "https://t.example/announce?passkey=K", Status: 2, NumSeeds: 5, NumLeechs: 2},
	})
	got, err := c.Trackers(context.Background(), hUp)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].URL != "https://t.example/announce?passkey=K" || !got[0].Enabled ||
		got[0].Seeders != 5 || got[0].Leechers != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestTrackerRowCarriesItsOwnMessage(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetTrackers(hUp, []fake.Tracker{
		{URL: "https://a.example/a", Status: 4, Msg: "unregistered torrent", NumSeeds: -1, NumLeechs: -1},
		{URL: "https://b.example/b", Status: 2, Msg: ""},
		{URL: "https://c.example/c", Status: 0, Msg: "off"},
	})
	got, err := c.Trackers(context.Background(), hUp)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Message != "unregistered torrent" || got[1].Message != "" || got[2].Message != "off" {
		t.Errorf("messages %q %q %q", got[0].Message, got[1].Message, got[2].Message)
	}
	if got[0].Seeders != 0 || got[0].Leechers != 0 {
		t.Errorf("unknown counts leaked: %+v", got[0])
	}
	if !got[0].Enabled || !got[1].Enabled || got[2].Enabled {
		t.Errorf("enabled: %v %v %v", got[0].Enabled, got[1].Enabled, got[2].Enabled)
	}
}

func TestInfoReadsPropertiesAndNeverLogsNothingSecret(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetProperties(hUp, map[string]any{
		"comment": "  hello ", "is_private": true, "creation_date": 1700000000, "total_downloaded": 12345,
	})
	got, err := c.Info(context.Background(), hUp)
	if err != nil {
		t.Fatal(err)
	}
	if f := one(t, srv, "torrents/properties").Form; f.Get("hash") != strings.ToLower(hUp) {
		t.Errorf("form %v", f)
	}
	want := client.Info{Comment: "hello", Private: true, Created: 1700000000, Downloaded: 12345}
	if got != want {
		t.Errorf("got %+v", got)
	}
}

func TestInfoWithNoCreationDateIsZero(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetProperties(hUp, map[string]any{"creation_date": -1})
	got, err := c.Info(context.Background(), hUp)
	if err != nil || got.Created != 0 || got.Private {
		t.Errorf("got %+v err %v", got, err)
	}
}

func TestInfoOfAnUnknownHashIsNotFound(t *testing.T) {
	c, _ := rigAt(t, "2.11.2")
	if _, err := c.Info(context.Background(), strings.Repeat("0", 40)); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestAddTrackerSendsTheURL(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.AddTracker(context.Background(), hUp, "https://t.example/announce"); err != nil {
		t.Fatal(err)
	}
	f := one(t, srv, "torrents/addTrackers").Form
	if f.Get("hash") != strings.ToLower(hUp) || f.Get("urls") != "https://t.example/announce" {
		t.Errorf("form %v", f)
	}
}

func TestTorrentFileBelow2811IsACapabilityOff(t *testing.T) {
	for v, want := range map[string]bool{"2.8.3": false, "2.8.10": false, "2.8.11": true, "2.9.3": true, "2.11.2": true} {
		c, _ := rigAt(t, v)
		if got := c.Capabilities().TorrentFile; got != want {
			t.Errorf("%s: TorrentFile %v, want %v", v, got, want)
		}
	}
	c, srv := rigAt(t, "2.8.3")
	_, err := c.TorrentFile(context.Background(), hUp)
	if !errors.Is(err, client.ErrNoTorrentFile) {
		t.Errorf("got %v", err)
	}
	if n := len(callsTo(srv, "torrents/export")); n != 0 {
		t.Errorf("%d export calls on 2.8.3", n)
	}
}

func TestTorrentFileReturnsTheBytes(t *testing.T) {
	c, srv := rigAt(t, "2.9.3")
	srv.SetExport(hUp, []byte("d4:infod4:name1:xee"))
	got, err := c.TorrentFile(context.Background(), hUp)
	if err != nil || string(got) != "d4:infod4:name1:xee" {
		t.Fatalf("got %q err %v", got, err)
	}
	if f := one(t, srv, "torrents/export").Form; f.Get("hash") != strings.ToLower(hUp) {
		t.Errorf("form %v", f)
	}
}

func TestTorrentFileWithNoMetadataIsNoTorrentFile(t *testing.T) {
	c, _ := rigAt(t, "2.9.3") // the fake answers 409 when it has no export
	if _, err := c.TorrentFile(context.Background(), hUp); !errors.Is(err, client.ErrNoTorrentFile) {
		t.Errorf("got %v", err)
	}
}

func TestTorrentFileOfAnUnknownHashIsNotFound(t *testing.T) {
	c, _ := rigAt(t, "2.9.3")
	if _, err := c.TorrentFile(context.Background(), strings.Repeat("0", 40)); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}
