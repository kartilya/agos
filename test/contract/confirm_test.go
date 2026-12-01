//go:build contract

package contract

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt"
)

// ConfirmLoaded is what Agos asks after every load, because a load answers OK
// whether or not rtorrent kept the torrent.
func TestConfirmLoaded(t *testing.T) {
	b, ctx := theBox, context.Background()

	t.Run("an unknown hash is not there", func(t *testing.T) {
		there, err := b.c.ConfirmLoaded(ctx, strings.Repeat("A", 40), "")
		if err != nil || there {
			t.Errorf("there=%v err=%v", there, err)
		}
	})

	t.Run("every command words an unknown hash the same way", func(t *testing.T) {
		unknown := strings.Repeat("B", 40)
		for _, m := range []string{"d.erase", "d.stop", "d.start", "d.close", "d.directory", "d.custom1", "d.name", "d.is_active"} {
			_, err := b.callErr(m, unknown)
			t.Logf("%s: %v", m, err)
			if !rt.IsNoSuchTorrent(err) {
				t.Errorf("%s on an unknown hash: %v is not recognised as no such torrent", m, err)
			}
		}
	})

	t.Run("how long rtorrent takes to list a loaded torrent", func(t *testing.T) {
		var worst time.Duration
		for i := 0; i < 5; i++ {
			p := b.newPayload(i%2 == 1, smallSize)
			file, hash := p.torrent(deadTracker)
			b.deploy(t, p, dlDir)
			b.cleanupTorrent(t, hash, p.name)
			start := time.Now()
			if err := b.c.LoadRaw(ctx, file, true, "Movies"); err != nil {
				t.Fatal(err)
			}
			var there bool
			var err error
			polls := 0
			for !there && time.Since(start) < 5*time.Second {
				polls++
				if there, err = b.c.ConfirmLoaded(ctx, hash, "Movies"); err != nil {
					t.Fatal(err)
				}
			}
			d := time.Since(start)
			t.Logf("load %d: listed after %v (%d polls)", i, d, polls)
			if !there {
				t.Fatalf("not listed after %v", d)
			}
			worst = max(worst, d)
			x, _ := b.find(t, hash)
			if !x.AppAdded || x.Label != "Movies" {
				t.Errorf("%+v", x)
			}
		}
		t.Logf("worst registration delay: %v", worst)
		if worst > 2*time.Second {
			t.Errorf("registration took %v: the 3 s wait in the add action is too tight", worst)
		}
	})

	t.Run("a torrent with no tracker", func(t *testing.T) {
		p := b.newPayload(false, smallSize)
		file, hash := p.torrent("") // no announce at all
		b.deploy(t, p, dlDir)
		b.cleanupTorrent(t, hash, p.name)
		if err := b.c.LoadRaw(ctx, file, true, ""); err != nil {
			t.Fatalf("the load itself answers OK: %v", err)
		}
		var there bool
		for start := time.Now(); !there && time.Since(start) < 3*time.Second; {
			there, _ = b.c.ConfirmLoaded(ctx, hash, "")
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("a trackerless torrent is kept: %v", there)
		// 0.15.5 drops it, 0.16.28 keeps it.
		if want := !strings.HasPrefix(b.version, "0.15."); there != want {
			t.Errorf("kept = %v on %s, want %v", there, b.version, want)
		}
	})

	t.Run("a failed extra is repaired", func(t *testing.T) {
		p := b.newPayload(false, smallSize)
		file, hash := p.torrent(deadTracker)
		b.deploy(t, p, dlDir)
		b.cleanupTorrent(t, hash, p.name)
		// The old, unquoted label: the load answers OK and the torrent is there
		// without its mark or label.
		if _, err := b.callErr("load.raw_start", "", file, "d.custom1.set=TV Shows", "d.custom.set=agos,1"); err != nil {
			t.Fatal(err)
		}
		b.waitFor(t, hash, "the torrent", func(client.Torrent) bool { return true })
		time.Sleep(300 * time.Millisecond)
		if x, _ := b.find(t, hash); x.AppAdded || x.Label != "" {
			t.Fatalf("not the broken state: %+v", x)
		}
		there, err := b.c.ConfirmLoaded(ctx, hash, "TV Shows")
		if err != nil || !there {
			t.Fatalf("there=%v err=%v", there, err)
		}
		x, _ := b.find(t, hash)
		if !x.AppAdded || x.Label != "TV Shows" || x.Added == 0 {
			t.Errorf("after the repair: %+v", x)
		}
	})

	// Magnet links: does rtorrent keep one that names no tracker? Asked of the
	// real thing, once per version, with and without tr=.
	t.Run("a magnet link with and without a tracker", func(t *testing.T) {
		for _, withTracker := range []bool{true, false} {
			p := b.newPayload(false, smallSize)
			_, hash := p.torrent(deadTracker)
			b.cleanupTorrent(t, hash, p.name)
			uri := "magnet:?xt=urn:btih:" + strings.ToLower(hash) + "&dn=" + url.QueryEscape(p.name)
			if withTracker {
				uri += "&tr=" + url.QueryEscape(deadTracker)
			}
			if err := b.c.LoadMagnet(ctx, uri, true, "Movies"); err != nil {
				t.Fatalf("the load itself answers OK: %v", err)
			}
			var there bool
			for start := time.Now(); !there && time.Since(start) < 3*time.Second; {
				there, _ = b.c.ConfirmLoaded(ctx, hash, "Movies")
				time.Sleep(50 * time.Millisecond)
			}
			t.Logf("%s, magnet with tracker=%v: kept=%v", b.version, withTracker, there)
			// The expectations below are what the first run on each version
			// showed.
			if want := withTracker || !strings.HasPrefix(b.version, "0.15."); there != want {
				t.Errorf("kept = %v for a magnet with tracker=%v on %s, want %v", there, withTracker, b.version, want)
			}
		}
	})
}
