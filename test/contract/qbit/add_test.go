//go:build contract

package contractqbit

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

func TestAddFileStoppedWithLabel(t *testing.T) {
	b := theBox
	p := b.newPayload(true, 500<<10)
	a := b.addFile(t, p, false, client.AddOptions{Start: false, Label: "contract-stopped"})
	x := b.waitFor(t, a.hash, "stopped", func(x client.Torrent) bool { return x.Status == client.StatusStopped })
	if x.Label != "contract-stopped" {
		t.Fatalf("Label %q", x.Label)
	}
	if x.Active || x.Complete {
		t.Fatalf("active=%v complete=%v for a stopped torrent with no data", x.Active, x.Complete)
	}
	if x.Size != p.size() {
		t.Fatalf("Size %d, want %d", x.Size, p.size())
	}
	// ConfirmAdded tags the torrent; the label stays.
	if ok, err := b.c.ConfirmAdded(t.Context(), a.hash, "contract-stopped"); err != nil || !ok {
		t.Fatalf("ConfirmAdded = %v, %v", ok, err)
	}
}

func TestAddFileStartedWithDataSeeds(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(true, 700<<10), true, client.AddOptions{Start: true, Label: "contract-seed"})
	x := b.waitFor(t, a.hash, "seeding", func(x client.Torrent) bool { return x.Complete && x.Status == client.StatusSeeding })
	if x.Label != "contract-seed" || !x.Active || x.Done != x.Size {
		t.Fatalf("label %q active %v done %d of %d", x.Label, x.Active, x.Done, x.Size)
	}
}

func TestAddFileRejectsGarbage(t *testing.T) {
	b := theBox
	err := b.c.AddFile(t.Context(), []byte("this is not a torrent"), strings.Repeat("A", 40), client.AddOptions{Start: false})
	if err == nil {
		t.Fatal("garbage was accepted")
	}
	var ut client.UserText
	if !errors.As(err, &ut) {
		t.Fatalf("error %v has no text for the person", err)
	}
}

func TestAddMagnet(t *testing.T) {
	b := theBox
	p := b.newPayload(false, 300<<10)
	_, hash := p.torrent(deadTracker, "", false)
	magnet := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s&tr=%s", strings.ToLower(hash), p.name, deadTracker)
	b.cleanup(t, hash, p)
	if err := b.c.AddMagnet(t.Context(), magnet, hash, client.AddOptions{Start: false, Label: "contract-magnet"}); err != nil {
		t.Fatal(err)
	}
	b.confirm(t, hash, "contract-magnet")
	x := b.waitFor(t, hash, "stopped with its label", func(x client.Torrent) bool {
		return x.Status == client.StatusStopped && x.Label == "contract-magnet"
	})
	if x.Complete {
		t.Fatal("a magnet with no metadata is complete")
	}
	// A hash that only a magnet link names has no .torrent file to give.
	if _, err := b.c.TorrentFile(t.Context(), hash); !errors.Is(err, client.ErrNoTorrentFile) {
		t.Fatalf("TorrentFile of a torrent with no metadata: %v", err)
	}
}

func TestAddedHashMatchesComputedHash(t *testing.T) {
	b := theBox
	// A single file, a folder, a private torrent and one with a comment: the
	// hash Agos reads from the file is the one qBittorrent lists.
	cases := []struct {
		name    string
		multi   bool
		comment string
		private bool
	}{{"single", false, "", false}, {"multi", true, "", false}, {"private", false, "", true}, {"comment", false, "hello", false}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := b.newPayload(c.multi, 400<<10)
			file, hash := p.torrent(deadTracker, c.comment, c.private)
			b.addBuilt(t, p, file, hash, true, client.AddOptions{Start: true})
			if _, ok := b.find(t, hash); !ok {
				t.Fatal("List does not hold the computed hash")
			}
		})
	}
}

func TestRecheckMakesPresentDataComplete(t *testing.T) {
	b := theBox
	p := b.newPayload(false, 800<<10)
	a := b.addFile(t, p, false, client.AddOptions{Start: false})
	x := b.waitFor(t, a.hash, "stopped", func(x client.Torrent) bool { return x.Status == client.StatusStopped })
	if x.Complete {
		t.Fatal("complete before there is data")
	}
	b.deploy(t, p)
	if err := b.c.Recheck(t.Context(), a.hash); err != nil {
		t.Fatal(err)
	}
	// The torrent was stopped; a recheck leaves it stopped and finished.
	x = b.waitFor(t, a.hash, "complete after the recheck", func(x client.Torrent) bool {
		return x.Complete && !x.Hashing && x.Done == p.size()
	})
	if x.Status != client.StatusStopped {
		t.Fatalf("status %q after a recheck of a stopped torrent", x.Status)
	}
	if err := b.c.Start(t.Context(), a.hash); err != nil {
		t.Fatal(err)
	}
	b.waitFor(t, a.hash, "seeding", func(x client.Torrent) bool { return x.Status == client.StatusSeeding && x.Complete })
}

func TestLabelRoundTrip(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	if x, _ := b.find(t, a.hash); x.Label != "" {
		t.Fatalf("a torrent added with no label has %q", x.Label)
	}
	name := fmt.Sprintf("contract-new-%d", time.Now().UnixNano())
	if err := b.c.SetLabel(t.Context(), a.hash, name); err != nil {
		t.Fatal(err)
	}
	b.waitFor(t, a.hash, "labelled", func(x client.Torrent) bool { return x.Label == name })
	// The same category again: createCategory answers 409 for an existing one.
	if err := b.c.SetLabel(t.Context(), a.hash, name); err != nil {
		t.Fatalf("second SetLabel: %v", err)
	}
	if err := b.c.SetLabel(t.Context(), a.hash, "Sub/Folder"); err != nil {
		t.Fatalf("nested category: %v", err)
	}
	b.waitFor(t, a.hash, "relabelled", func(x client.Torrent) bool { return x.Label == "Sub/Folder" })
	if err := b.c.SetLabel(t.Context(), a.hash, ""); err != nil {
		t.Fatalf("clearing: %v", err)
	}
	b.waitFor(t, a.hash, "unlabelled", func(x client.Torrent) bool { return x.Label == "" })
}

func TestBadCategoryIsErrBadLabel(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	// CheckLabel passes these; qBittorrent refuses them.
	for _, bad := range []string{"/lead", "trail/", "a//b"} {
		if err := b.c.CheckLabel(bad); err != nil {
			t.Logf("%q: refused by CheckLabel already: %v", bad, err)
			continue
		}
		err := b.c.SetLabel(t.Context(), a.hash, bad)
		if !errors.Is(err, client.ErrBadLabel) {
			t.Errorf("SetLabel(%q) = %v, want ErrBadLabel", bad, err)
		}
		err = b.c.AddFile(t.Context(), []byte("x"), "", client.AddOptions{Label: bad})
		if err == nil {
			t.Errorf("AddFile with category %q succeeded", bad)
		}
	}
}
