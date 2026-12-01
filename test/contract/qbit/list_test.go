//go:build contract

package contractqbit

import (
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
)

func TestConnectReadsVersion(t *testing.T) {
	major, minor, patch := theBox.c.APIVersion()
	t.Logf("Web API %d.%d.%d", major, minor, patch)
	if major != 2 || minor < 8 {
		t.Fatalf("Web API %d.%d.%d", major, minor, patch)
	}
	if !theBox.c.Capabilities().TorrentFile {
		t.Fatal("TorrentFile capability is off")
	}
}

func TestListHoldsAdded(t *testing.T) {
	b := theBox
	// That a fresh qBittorrent lists nothing is checked in TestMain, before
	// any test has run.
	p := b.newPayload(false, 600<<10)
	a := b.addFile(t, p, true, client.AddOptions{Start: true})
	x := b.waitFor(t, a.hash, "seeding", func(x client.Torrent) bool { return x.Complete && x.Status == client.StatusSeeding })
	if x.Name != p.name || x.Size != p.size() || x.Done != p.size() {
		t.Fatalf("name %q size %d done %d, want %q %d", x.Name, x.Size, x.Done, p.name, p.size())
	}
	if x.Hash != strings.ToUpper(x.Hash) || len(x.Hash) != 40 {
		t.Fatalf("hash %q is not 40 upper-case hex digits", x.Hash)
	}
	if x.Dir != "/downloads" {
		t.Fatalf("Dir %q", x.Dir)
	}
	if !x.Active || x.Hashing {
		t.Fatalf("active=%v hashing=%v", x.Active, x.Hashing)
	}
	if x.Added == 0 {
		t.Fatal("Added is 0")
	}
	// qBittorrent 4.6.7 names the tracker in the list only once one has
	// answered, and this one never does; TrackerHosts reads the tracker list.
	if x.Tracker != "" && x.Tracker != "tracker.invalid" {
		t.Fatalf("Tracker %q", x.Tracker)
	}
	t.Logf("List's Tracker for a tracker that never answers: %q", x.Tracker)
}

func TestTrackerHostsByPost(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	other := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	got, err := b.c.TrackerHosts(t.Context(), []string{a.hash, strings.Repeat("0", 40)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[a.hash] != "tracker.invalid" {
		t.Fatalf("TrackerHosts = %v", got)
	}
	if _, ok := got[other.hash]; ok {
		t.Fatal("TrackerHosts returned a hash that was not asked for")
	}
}

func TestPresentAndUnknownHash(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	for hash, want := range map[string]bool{a.hash: true, strings.Repeat("A", 40): false} {
		got, err := b.c.Present(t.Context(), hash)
		if err != nil || got != want {
			t.Fatalf("Present(%s) = %v, %v; want %v", hash, got, err, want)
		}
	}
}
