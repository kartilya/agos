package qbit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit/fake"
)

func listRig(t testing.TB) (*Client, *fake.Server) {
	t.Helper()
	srv := fake.New("2.11.2")
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL()})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, srv
}

func TestStatusMapping(t *testing.T) {
	cases := map[client.Status][]string{
		client.StatusDownloading: {"downloading", "stalledDL", "metaDL", "forcedMetaDL", "forcedDL", "queuedDL", "allocating"},
		client.StatusSeeding:     {"uploading", "stalledUP", "forcedUP", "queuedUP"},
		client.StatusStopped:     {"pausedDL", "pausedUP", "stoppedDL", "stoppedUP"},
		client.StatusChecking:    {"checkingDL", "checkingUP", "checkingResumeData"},
		client.StatusError:       {"error", "missingFiles"},
		client.StatusMoving:      {"moving"},
	}
	for want, states := range cases {
		for _, st := range states {
			// Progress must not matter for a known state.
			for _, p := range []float64{0, 0.5, 1} {
				if got := statusOf(st, p); got != want {
					t.Errorf("statusOf(%q, %v) = %q, want %q", st, p, got, want)
				}
			}
		}
	}
}

func TestUnknownStateFallsBackByProgress(t *testing.T) {
	if got := statusOf("somethingNew", 0.4); got != client.StatusDownloading {
		t.Errorf("0.4: %q", got)
	}
	if got := statusOf("somethingNew", 1); got != client.StatusSeeding {
		t.Errorf("1: %q", got)
	}
}

func TestListMapsEveryField(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{
		Hash: "abcdef0123456789abcdef0123456789abcdef01", Name: "Show.S01", State: "uploading",
		Category: "TV", SavePath: "/data/TV", Size: 5000, Progress: 1, Completed: 5000,
		Uploaded: 900, Upspeed: 11, Dlspeed: 22, Ratio: 1.88, AddedOn: 1700000000,
		CompletionOn: 1700001000, NumLeechs: 3, NumSeeds: 4,
		Tracker: "https://Tracker.example:8443/announce?passkey=SECRET",
	})
	got, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d torrents", len(got))
	}
	want := client.Torrent{
		Hash: "ABCDEF0123456789ABCDEF0123456789ABCDEF01", Name: "Show.S01", Label: "TV", Dir: "/data/TV",
		Size: 5000, Done: 5000, UpTotal: 900, UpRate: 11, DownRate: 22, Ratio: 1.88,
		Added: 1700000000, Finished: 1700001000, Peers: 7, Seeds: 4,
		Complete: true, Active: true, Status: client.StatusSeeding, Tracker: "tracker.example",
	}
	if got[0] != want {
		t.Errorf("got  %+v\nwant %+v", got[0], want)
	}
	if got[0].Message != "" {
		t.Errorf("Message %q", got[0].Message)
	}
}

func TestListFlags(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", State: "pausedDL", Progress: 0.3})
	srv.Add(fake.Torrent{Hash: "bb", State: "stalledDL", Progress: 0.3})
	srv.Add(fake.Torrent{Hash: "cc", State: "checkingUP", Progress: 1})
	got, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]client.Torrent{}
	for _, x := range got {
		by[x.Hash] = x
	}
	if a := by["AA"]; a.Active || a.Complete || a.Status != client.StatusStopped {
		t.Errorf("paused: %+v", a)
	}
	if b := by["BB"]; !b.Active || b.Complete {
		t.Errorf("stalled download: %+v", b)
	}
	if x := by["CC"]; x.Active || !x.Complete || !x.Hashing {
		t.Errorf("checking: %+v", x)
	}
}

func TestInfiniteRatioIsZero(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", State: "uploading", Progress: 1, Ratio: -1})
	got, err := c.List(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].Ratio != 0 {
		t.Errorf("ratio %v", got[0].Ratio)
	}
}

func TestCompletionOnZeroOrNegativeIsNotFinished(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", CompletionOn: 0})
	srv.Add(fake.Torrent{Hash: "bb", CompletionOn: -1})
	got, err := c.List(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	for _, x := range got {
		if x.Finished != 0 {
			t.Errorf("%s finished %d", x.Hash, x.Finished)
		}
	}
}

func TestTrackerHostNeverCarriesThePath(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", Tracker: "https://t.example/announce?passkey=SECRET"})
	srv.Add(fake.Torrent{Hash: "bb", Tracker: ""})
	srv.Add(fake.Torrent{Hash: "cc", Tracker: "::not a url::SECRET"})
	got, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprintf("%+v", got), "SECRET") {
		t.Fatalf("SECRET leaked: %+v", got)
	}
	for _, x := range got {
		if x.Hash == "AA" && x.Tracker != "t.example" {
			t.Errorf("tracker %q", x.Tracker)
		}
		if x.Hash != "AA" && x.Tracker != "" {
			t.Errorf("%s tracker %q", x.Hash, x.Tracker)
		}
	}
	hosts, err := c.TrackerHosts(context.Background(), []string{"AA", "BB", "CC"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(hosts), "SECRET") || hosts["AA"] != "t.example" || len(hosts) != 1 {
		t.Errorf("hosts %v", hosts)
	}
}

func TestTrackerHostsAsksOnlyForTheGivenHashes(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", Tracker: "http://a.example/x"})
	srv.Add(fake.Torrent{Hash: "bb", Tracker: "http://b.example/x"})
	srv.Add(fake.Torrent{Hash: "cc", Tracker: "http://c.example/x"})
	hosts, err := c.TrackerHosts(context.Background(), []string{"AA", "CC"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts["AA"] != "a.example" || hosts["CC"] != "c.example" {
		t.Errorf("hosts %v", hosts)
	}
	var seen string
	for _, call := range srv.Calls() {
		if strings.HasSuffix(call.Path, "torrents/info") {
			seen = call.Form.Get("hashes")
		}
	}
	if seen != "aa|cc" {
		t.Errorf("hashes sent %q", seen)
	}
	n := len(srv.Calls())
	if h, err := c.TrackerHosts(context.Background(), nil); err != nil || len(h) != 0 || len(srv.Calls()) != n {
		t.Errorf("empty ask: %v %v, %d calls", h, err, len(srv.Calls())-n)
	}
}

func TestListErrorsAreTheClientsOwn(t *testing.T) {
	c, srv := listRig(t)
	srv.Close()
	if _, err := c.List(context.Background()); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("err %v", err)
	}
}

func BenchmarkList6000(b *testing.B) {
	c, srv := listRig(b)
	for i := 0; i < 6000; i++ {
		srv.Add(fake.Torrent{
			Hash: fmt.Sprintf("%040x", i), Name: fmt.Sprintf("Some.Show.S01E%04d.1080p.WEB-DL", i),
			State: "uploading", Category: "TV", SavePath: "/data/Media/TV", Size: 1 << 30, Progress: 1,
			Completed: 1 << 30, Uploaded: 5 << 30, Ratio: 5, AddedOn: 1700000000, CompletionOn: 1700001000,
			NumSeeds: 2, Tracker: "https://tracker.example/announce?passkey=0123456789abcdef",
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got, err := c.List(context.Background()); err != nil || len(got) != 6000 {
			b.Fatal(err, len(got))
		}
	}
}

// qBittorrent 4.6.7 leaves a torrent's "tracker" empty until a tracker has
// answered, where 5.3.1 names the first one. TrackerHosts then reads the
// torrent's own tracker list, and skips the DHT, PeX and LSD rows in it.
func TestTrackerHostsFallsBackToTheTrackerList(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", Tracker: ""})
	srv.Add(fake.Torrent{Hash: "bb", Tracker: ""})
	srv.SetTrackers("aa", []fake.Tracker{
		{URL: "** [DHT] **"}, {URL: "** [PeX] **"}, {URL: "** [LSD] **"},
		{URL: "http://Dead.Example:6969/announce?passkey=SECRET", Status: 1},
	})
	hosts, err := c.TrackerHosts(context.Background(), []string{"AA", "BB"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts["AA"] != "dead.example" {
		t.Fatalf("hosts %v", hosts)
	}
}

// One torrent's tracker list failing for a reason of its own skips that
// torrent; the hosts already found are returned.
func TestTrackerHostsSkipsATorrentWhoseFallbackFails(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", Tracker: "http://a.example/x"})
	srv.Add(fake.Torrent{Hash: "bb", Tracker: ""})
	srv.Add(fake.Torrent{Hash: "cc", Tracker: "http://c.example/x"})
	srv.Fail("torrents/trackers", 400)
	hosts, err := c.TrackerHosts(context.Background(), []string{"AA", "BB", "CC"})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(hosts) != 2 || hosts["AA"] != "a.example" || hosts["CC"] != "c.example" {
		t.Fatalf("hosts %v", hosts)
	}
}

// An unavailable client ends the call: more requests would go nowhere.
func TestTrackerHostsEndsWhenTheClientIsUnavailable(t *testing.T) {
	c, srv := listRig(t)
	srv.Add(fake.Torrent{Hash: "aa", Tracker: "http://a.example/x"})
	srv.Add(fake.Torrent{Hash: "bb", Tracker: ""})
	srv.Add(fake.Torrent{Hash: "cc", Tracker: ""})
	srv.Fail("torrents/trackers", 500)
	hosts, err := c.TrackerHosts(context.Background(), []string{"AA", "BB", "CC"})
	if !errors.Is(err, client.ErrUnavailable) || hosts != nil {
		t.Fatalf("hosts %v, err %v", hosts, err)
	}
	n := 0
	for _, call := range srv.Calls() {
		if strings.HasSuffix(call.Path, "torrents/trackers") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d tracker-list requests after the first failure, want 1", n)
	}
}
