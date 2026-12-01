//go:build contract

package contract

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

// Carry 17: Files, Peers and Trackers on real rtorrent, with real rows.
func TestDetail(t *testing.T) {
	b, ctx := theBox, t.Context()

	t.Run("every method exists", func(t *testing.T) {
		res, ok := b.call(t, "system.listMethods").([]any)
		if !ok {
			t.Fatal("system.listMethods is not a list")
		}
		have := map[string]bool{}
		for _, m := range res {
			if s, ok := m.(string); ok {
				have[s] = true
			}
		}
		for _, m := range []string{"f.multicall", "p.multicall", "t.multicall", "f.path", "f.size_bytes", "f.completed_chunks",
			"f.size_chunks", "f.priority", "p.address", "p.client_version", "p.down_rate", "p.up_rate", "p.completed_percent",
			"t.url", "t.is_enabled", "t.scrape_complete", "t.scrape_incomplete", "t.activity_time_last",
			"t.is_enabled.set", "d.tracker.insert", "d.tracker_announce", "d.save_full_session",
			"f.priority.set", "d.update_priorities"} {
			if !have[m] {
				t.Errorf("%s is not a method of this rtorrent", m)
			}
		}
	})

	t.Run("files", func(t *testing.T) {
		for _, multi := range []bool{false, true} {
			p := b.newPayload(multi, smallSize)
			a := b.add(t, p, "")
			files, err := b.c.Files(ctx, a.hash)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("multi=%v files: %+v", multi, files)
			if len(files) != len(p.files) {
				t.Fatalf("%d files, want %d", len(files), len(p.files))
			}
			for i, f := range files {
				want := p.files[i]
				if f.Path != want.rel || f.Size != int64(len(want.data)) || f.Done != f.Size || f.Priority != 1 {
					t.Errorf("file %d = %+v, want path %q size %d complete, priority 1", i, f, want.rel, len(want.data))
				}
			}
		}
	})

	t.Run("trackers", func(t *testing.T) {
		a := b.add(t, b.newPayload(false, smallSize), "")
		b.waitFor(t, a.hash, "the tracker to be tried", func(x client.Torrent) bool { return x.Message != "" })
		list, err := b.c.Trackers(ctx, a.hash)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("trackers: %+v", list)
		if len(list) != 1 || list[0].URL != deadTracker || !list[0].Enabled {
			t.Errorf("trackers = %+v", list)
		}
	})

	t.Run("file priorities are set one by one and all at once", func(t *testing.T) {
		p := b.newPayload(true, smallSize)
		a := b.add(t, p, "")
		want := func(when string, each func(i int) int) {
			t.Helper()
			files, err := b.c.Files(ctx, a.hash)
			if err != nil || len(files) != len(p.files) {
				t.Fatalf("%s: %+v, %v", when, files, err)
			}
			for i, f := range files {
				if f.Priority != each(i) {
					t.Errorf("%s: file %d has priority %d, want %d", when, i, f.Priority, each(i))
				}
			}
		}
		if err := b.c.SetFilePriorities(ctx, a.hash, []int{0}, client.PrioritySkip); err != nil {
			t.Fatal(err)
		}
		want("after skipping the first", func(i int) int {
			if i == 0 {
				return client.PrioritySkip
			}
			return client.PriorityNormal
		})
		if err := b.c.SetAllFilePriorities(ctx, a.hash, client.PriorityHigh); err != nil {
			t.Fatal(err)
		}
		want("after setting all high", func(int) int { return client.PriorityHigh })
		if err := b.c.SetFilePriorities(ctx, a.hash, []int{len(p.files)}, client.PrioritySkip); err == nil {
			t.Error("a priority for a file the torrent does not have was accepted")
		}
	})

	t.Run("a tracker is switched off and on, added, and asked again", func(t *testing.T) {
		a := b.add(t, b.newPayload(false, smallSize), "")
		for _, on := range []bool{false, true} {
			if err := b.c.SetTrackerEnabled(ctx, a.hash, 0, on); err != nil {
				t.Fatalf("enabled=%v: %v", on, err)
			}
			list, err := b.c.Trackers(ctx, a.hash)
			if err != nil || len(list) != 1 || list[0].Enabled != on {
				t.Fatalf("after enabled=%v: %+v, %v", on, list, err)
			}
		}
		if err := b.c.SetTrackerEnabled(ctx, a.hash, 5, false); err == nil {
			t.Error("switching off a tracker the torrent does not have was accepted")
		}
		const second = "http://127.0.0.1:9/second"
		if err := b.c.AddTracker(ctx, a.hash, 1, second); err != nil {
			t.Fatal(err)
		}
		list, err := b.c.Trackers(ctx, a.hash)
		t.Logf("trackers after the add: %+v", list)
		if err != nil || len(list) != 2 || list[0].URL != deadTracker || list[1].URL != second || !list[1].Enabled {
			t.Fatalf("after the add: %+v, %v", list, err)
		}
		if err := b.c.Announce(ctx, a.hash); err != nil {
			t.Fatalf("announce: %v", err)
		}
	})

	t.Run("peers", func(t *testing.T) {
		a := b.add(t, b.newPayload(false, smallSize), "")
		if list, err := b.c.Peers(ctx, a.hash); err != nil || len(list) != 0 {
			t.Errorf("peers with none connected: %+v, %v", list, err)
		}
		// Connect to rtorrent's own peer port from inside the container, say
		// the BitTorrent handshake and send an empty bitfield and "interested",
		// then hold the connection open. (A peer that stays silent after the
		// handshake is dropped at once.)
		raw, _ := hex.DecodeString(a.hash)
		var esc strings.Builder
		for _, c := range raw {
			fmt.Fprintf(&esc, `\x%02x`, c)
		}
		script := fmt.Sprintf(`exec 3<>/dev/tcp/127.0.0.1/6999 && printf '\x13BitTorrent protocol\x00\x00\x00\x00\x00\x00\x00\x00%s-XX0001-abcdefghijkl' >&3 && head -c 68 <&3 >/dev/null; printf '\x00\x00\x00\x03\x05\x00\x00\x00\x00\x00\x01\x02' >&3; sleep 6`, esc.String())
		done := make(chan error, 1)
		go func() { out, err := b.exec(nil, false, "bash", "-c", script); _ = out; done <- err }()
		var peers []client.Peer
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			list, err := b.c.Peers(ctx, a.hash)
			if err != nil {
				t.Fatal(err)
			}
			if len(list) > 0 {
				peers = list
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("peers: %+v", peers)
		if len(peers) == 0 {
			t.Fatal("a handshake on the peer port never showed as a peer")
		}
		if peers[0].Address != "127.0.0.1" || peers[0].Client == "" {
			t.Errorf("unexpected peer: %+v", peers[0])
		}
		<-done
	})
}
