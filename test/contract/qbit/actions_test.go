//go:build contract

package contractqbit

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

func TestStartAndStop(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 400<<10), true, client.AddOptions{Start: true})
	b.waitFor(t, a.hash, "seeding", func(x client.Torrent) bool { return x.Status == client.StatusSeeding })
	if err := b.c.Stop(t.Context(), a.hash); err != nil {
		t.Fatal(err)
	}
	x := b.waitFor(t, a.hash, "stopped", func(x client.Torrent) bool { return x.Status == client.StatusStopped })
	if x.Active || !x.Complete {
		t.Fatalf("stopped torrent: active=%v complete=%v", x.Active, x.Complete)
	}
	if err := b.c.Start(t.Context(), a.hash); err != nil {
		t.Fatal(err)
	}
	b.waitFor(t, a.hash, "seeding again", func(x client.Torrent) bool { return x.Status == client.StatusSeeding && x.Active })
}

func TestRecheckAndAnnounce(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 3<<20), true, client.AddOptions{Start: true})
	b.waitFor(t, a.hash, "seeding", func(x client.Torrent) bool { return x.Status == client.StatusSeeding })
	if err := b.c.Recheck(t.Context(), a.hash); err != nil {
		t.Fatal(err)
	}
	// Whether the check is seen depends on how fast it is; the end state is
	// what counts.
	b.waitFor(t, a.hash, "seeding after the check", func(x client.Torrent) bool {
		return x.Status == client.StatusSeeding && x.Complete && !x.Hashing
	})
	if err := b.c.Announce(t.Context(), a.hash); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveKeepsDataOrDeletesIt(t *testing.T) {
	b := theBox
	keep := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	gone := b.addFile(t, b.newPayload(true, 300<<10), true, client.AddOptions{Start: true})
	if err := b.c.Remove(t.Context(), keep.hash, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.find(t, keep.hash); ok {
		t.Fatal("still listed after Remove")
	}
	if !b.dataExists(keep.p) {
		t.Fatal("Remove without data deleted the data")
	}
	if err := b.c.Remove(t.Context(), gone.hash, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.find(t, gone.hash); ok {
		t.Fatal("still listed after Remove with data")
	}
	// qBittorrent deletes the files after it has dropped the torrent.
	deadline := time.Now().Add(10 * time.Second)
	for b.dataExists(gone.p) && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if b.dataExists(gone.p) {
		left, _ := filepath.Glob(filepath.Join(b.dir, gone.p.name, "*"))
		t.Fatalf("Remove with data left the data: %v", left)
	}
	// qBittorrent answers 200 for a hash it does not hold; Agos says not found.
	err := b.c.Remove(t.Context(), strings.Repeat("B", 40), true)
	if !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("Remove of an unknown hash: %v", err)
	}
}

func TestSpeedLimitsRoundTrip(t *testing.T) {
	b := theBox
	down0, up0, err := b.c.SpeedLimits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.c.SetSpeedLimits(t.Context(), down0, up0) })
	if err := b.c.SetSpeedLimits(t.Context(), 1500, 250); err != nil {
		t.Fatal(err)
	}
	down, up, err := b.c.SpeedLimits(t.Context())
	if err != nil || down != 1500 || up != 250 {
		t.Fatalf("limits = %d, %d, %v; want 1500, 250", down, up, err)
	}
	if err := b.c.SetSpeedLimits(t.Context(), 0, 0); err != nil {
		t.Fatal(err)
	}
	down, up, err = b.c.SpeedLimits(t.Context())
	if err != nil || down != 0 || up != 0 {
		t.Fatalf("limits = %d, %d, %v; want no limit", down, up, err)
	}
}

func TestActionsOnUnknownHash(t *testing.T) {
	b := theBox
	h := strings.Repeat("C", 40)
	if _, err := b.c.Files(t.Context(), h); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("Files: %v", err)
	}
	if _, err := b.c.Trackers(t.Context(), h); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("Trackers: %v", err)
	}
	if _, err := b.c.Info(t.Context(), h); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("Info: %v", err)
	}
	if _, err := b.c.Peers(t.Context(), h); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("Peers: %v", err)
	}
}
