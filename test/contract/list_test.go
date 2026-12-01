//go:build contract

package contract

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/torrentfile"
	"getagos.app/agos/internal/xmlrpc"
)

const smallSize = 4 << 20

// Carries 1-3: the wire format, and that List returns every field for a
// complete single-file and multi-file torrent without any configuration.
func TestList(t *testing.T) {
	b := theBox
	methods := b.call(t, "system.listMethods").([]any)
	has := func(m string) bool { return slices.Contains(methods, any(m)) }
	t.Logf("rtorrent %s: d.multicall2 listed: %v, d.multicall.filtered listed: %v", b.version, has("d.multicall2"), has("d.multicall.filtered"))
	if !has("d.multicall2") && !has("d.multicall.filtered") {
		t.Fatal("neither multicall exists")
	}
	// Both multicalls, called the way List calls them, work wherever they are
	// listed.
	for _, m := range []string{"d.multicall2", "d.multicall.filtered"} {
		if !has(m) {
			continue
		}
		args := []any{"", "main"}
		if m == "d.multicall.filtered" {
			args = append(args, "")
		}
		args = append(args, "d.hash=", "d.is_active=")
		if _, err := b.callErr(m, args...); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	for _, multi := range []bool{false, true} {
		kind := map[bool]string{false: "single", true: "multi"}[multi]
		t.Run(kind, func(t *testing.T) {
			before := time.Now().Add(-5 * time.Second).Unix()
			a := b.add(t, b.newPayload(multi, smallSize), "TV Shows")
			got, _ := b.find(t, a.hash)
			t.Logf("%+v", got)
			wantDir, wantBase := dlDir, dlDir+"/"+a.p.name
			if multi {
				wantDir = wantBase
			}
			check := func(name string, ok bool) {
				if !ok {
					t.Errorf("%s is wrong in %+v", name, got)
				}
			}
			check("Hash", got.Hash == a.hash)
			check("Name", got.Name == a.p.name)
			check("Label", got.Label == "TV Shows")
			check("Dir", got.Dir == wantDir)
			check("BasePath", got.BasePath == wantBase)
			check("Size", got.Size == a.p.size())
			check("Done", got.Done == got.Size)
			check("Added", got.Added >= before && got.Added <= time.Now().Unix())
			check("AppAdded", got.AppAdded)
			check("Multi", got.Multi == multi)
			check("Complete", got.Complete)
			check("Active", got.Active)
			check("Hashing", !got.Hashing)
			check("Finished", got.Finished >= before && got.Finished <= time.Now().Unix())
			check("rates, totals, ratio and peers", got.UpRate == 0 && got.DownRate == 0 && got.UpTotal == 0 && got.Ratio == 0 && got.Peers == 0)
			if got.DataPath() != wantBase {
				t.Errorf("DataPath = %q, want %q", got.DataPath(), wantBase)
			}
			// The message is the tracker's complaint: nothing listens on port 1.
			waitUntil(t, "the tracker message", func() bool { x, _ := b.find(t, a.hash); got = x; return x.Message != "" })
			t.Logf("message %q gives status %q", got.Message, got.Status)
			if got.Status != client.StatusSeeding {
				t.Errorf("a seeding torrent whose tracker refused the connection has status %q (message %q)", got.Status, got.Message)
			}
		})
	}
}

// Carry 4: text that is not valid UTF-8 or XML in a torrent's name does not
// break List.
func TestListSurvivesBadText(t *testing.T) {
	b, ctx := theBox, context.Background()
	good := b.add(t, b.newPayload(false, 1<<20), "")
	for _, name := range []string{"caf\xe9 latin1 \xff\xfe.bin", "ctl\x01\x02 chars\x1f.bin", "nul-free \xef\xbf\xbe noncharacter.bin"} {
		p := payload{name: name, files: []pfile{{name, randBytes(uint64(b.unique()), 300000)}}}
		file, hash := p.torrent(deadTracker)
		b.cleanupTorrent(t, hash, "x-never-exists")
		_, err := b.callErr("load.raw", "", file) // not started: no data needed
		if err != nil {
			t.Fatalf("load.raw of %q: %v", name, err)
		}
		var x client.Torrent
		var found bool
		waitUntil(t, "the odd torrent to appear", func() bool {
			list, err := b.c.List(ctx)
			if err != nil {
				t.Fatalf("List with a torrent named %q: %v", name, err)
			}
			for _, y := range list {
				if y.Hash == hash {
					x, found = y, true
				}
			}
			return found
		})
		t.Logf("name %q came back as %q", name, x.Name)
		if x.Hash != hash {
			t.Errorf("hash %q", x.Hash)
		}
		if _, ok := b.find(t, good.hash); !ok {
			t.Errorf("a torrent with an odd name hid the others")
		}
		b.callErr("d.erase", hash)
	}
}

// Carries 5-7: loading with start, the extra commands, labels and magnets.
func TestLoad(t *testing.T) {
	b, ctx := theBox, context.Background()

	t.Run("start=true leaves the torrent started", func(t *testing.T) {
		for _, multi := range []bool{false, true} {
			a := b.add(t, b.newPayload(multi, smallSize), "Movies") // waits for complete and active
			x, _ := b.find(t, a.hash)
			if !x.Active || !x.Complete || x.Label != "Movies" || !x.AppAdded || x.Added == 0 {
				t.Errorf("multi=%v: %+v", multi, x)
			}
		}
	})

	t.Run("start=false leaves it stopped", func(t *testing.T) {
		p := b.newPayload(false, smallSize)
		file, hash := p.torrent(deadTracker)
		b.deploy(t, p, dlDir)
		b.cleanupTorrent(t, hash, p.name)
		if err := b.c.LoadRaw(ctx, file, false, "Stopped"); err != nil {
			t.Fatal(err)
		}
		b.waitFor(t, hash, "the torrent", func(x client.Torrent) bool { return x.Label == "Stopped" })
		time.Sleep(300 * time.Millisecond)
		x, _ := b.find(t, hash)
		t.Logf("loaded without start: %+v", x)
		if x.Active || !x.AppAdded {
			t.Errorf("%+v", x)
		}
		if x.BasePath != "" {
			t.Logf("d.base_path of a torrent never opened is %q", x.BasePath)
		}
		if got, want := x.DataPath(), dlDir+"/"+p.name; got != want {
			t.Errorf("DataPath of a torrent never opened = %q, want %q", got, want)
		}
	})

	t.Run("a failing extra command stops the start", func(t *testing.T) {
		// What the owner saw on 0.16.10: a load.raw_start whose extra command
		// fails leaves the torrent stopped, and later extras do not run.
		p := b.newPayload(false, smallSize)
		file, hash := p.torrent(deadTracker)
		b.deploy(t, p, dlDir)
		b.cleanupTorrent(t, hash, p.name)
		if _, err := b.callErr("load.raw_start", "", file, "d.custom1.set=TV Shows", "d.custom.set=agos,1"); err != nil {
			t.Fatal(err)
		}
		b.waitFor(t, hash, "the torrent", func(x client.Torrent) bool { return true })
		time.Sleep(500 * time.Millisecond)
		x, _ := b.find(t, hash)
		t.Logf("unquoted label with a space: %+v", x)
		if x.Active || x.AppAdded || x.Label != "" || !strings.Contains(x.Message, "Command on torrent creation failed") {
			t.Errorf("expected a stopped, unmarked torrent with a creation error: %+v", x)
		}
	})

	t.Run("labels", func(t *testing.T) {
		for _, label := range []string{"TV Shows", " padded ", "Café", "日本語", "a b  c", "x'y", "100%", "back`tick", "a&b|c<d>e*?"} {
			a := b.add(t, b.newPayload(false, 300000), label)
			x, _ := b.find(t, a.hash)
			if x.Label != label {
				t.Errorf("label %q came back as %q (msg %q)", label, x.Label, x.Message)
			}
			if !x.Active || !x.AppAdded {
				t.Errorf("label %q: torrent %+v", label, x)
			}
		}
		// What CheckLabel refuses is refused before anything is sent, and
		// SetLabel takes any text.
		for _, label := range []string{"a,b", "a;b", `a"b`, `a\b`, "a{b}", "a$b", "a\nb"} {
			if err := rt.CheckLabel(label); !errors.Is(err, rt.ErrBadLabel) {
				t.Errorf("CheckLabel(%q) = %v", label, err)
			}
		}
		a := b.add(t, b.newPayload(false, 300000), "")
		for _, label := range []string{"a,b", "a;b", `a"b`, `a\b`, "a{b}", "a$b", " x ", "ünï ☕", ""} {
			if err := b.c.SetLabel(ctx, a.hash, label); err != nil {
				t.Errorf("SetLabel(%q): %v", label, err)
				continue
			}
			if x, _ := b.find(t, a.hash); x.Label != label {
				t.Errorf("SetLabel(%q) reads back as %q", label, x.Label)
			}
		}
	})

	t.Run("the added mark and time", func(t *testing.T) {
		a := b.add(t, b.newPayload(false, 300000), "")
		if got := b.str(t, "d.custom", a.hash, "agos"); got != "1" {
			t.Errorf("custom agos = %q", got)
		}
		if got := b.str(t, "d.custom", a.hash, "addtime"); got == "" || got == "0" {
			t.Errorf("custom addtime = %q", got)
		}
		if got := b.str(t, "d.custom", a.hash, "nothing-set"); got != "" {
			t.Errorf("an unset custom field reads %q, not empty", got)
		}
	})

	t.Run("a magnet link is accepted", func(t *testing.T) {
		for _, start := range []bool{false, true} {
			hash := fmt.Sprintf("%040X", 0xA6A60000+b.unique())
			uri := "magnet:?xt=urn:btih:" + hash + "&dn=contract+test"
			t.Cleanup(func() { b.callErr("d.erase", hash) })
			if err := b.c.LoadMagnet(ctx, uri, start, "Magnets"); err != nil {
				t.Fatalf("LoadMagnet(start=%v): %v", start, err)
			}
		}
		time.Sleep(500 * time.Millisecond)
		if _, err := b.c.List(ctx); err != nil {
			t.Errorf("List after a magnet: %v", err)
		}
	})
}

// bigTorrent builds a torrent file of about n bytes that names data that does
// not exist: pieces are random hashes. It is only ever loaded, never started.
func bigTorrent(name string, n int) []byte {
	pieces := randBytes(uint64(n), n)
	info := map[string]any{"name": name, "piece length": 16384, "length": len(pieces) / 20 * 16384, "pieces": pieces[:len(pieces)/20*20]}
	return bencode(map[string]any{"info": info, "announce": deadTracker})
}

// requestSize and neededLimit are internal/api/add.go's, which is what raises
// the limit before a big file is loaded.
func requestSize(n int64) int64 { return 4*((n+2)/3) + 64<<10 }
func neededLimit(n int64) int64 { return requestSize(n) + 1<<20 }

// Carries 1 and 8: i8 values, the size limit, and a request over it.
func TestXMLRPCLimit(t *testing.T) {
	b, ctx := theBox, context.Background()
	orig, err := b.c.XMLRPCLimit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("network.xmlrpc.size_limit starts at %d", orig)
	// 16 MiB on 0.15.5 and 64 MiB on 0.16.28.
	wantOrig := map[bool]int64{true: 16 << 20, false: 64 << 20}[strings.HasPrefix(b.version, "0.15.")]
	if orig != wantOrig {
		t.Errorf("the default limit is %d, want %d", orig, wantOrig)
	}
	t.Cleanup(func() { b.c.SetXMLRPCLimit(ctx, orig) })

	// <i8> in a request.
	for _, n := range []int64{1 << 20, orig} {
		if err := b.c.SetXMLRPCLimit(ctx, n); err != nil {
			t.Fatalf("SetXMLRPCLimit(%d): %v", n, err)
		}
		if got, err := b.c.XMLRPCLimit(ctx); err != nil || got != n {
			t.Fatalf("limit reads %d, %v after setting %d", got, err, n)
		}
	}
	// A value over 32 bits: 0.15.5 takes it; 0.16.28 refuses it with fault
	// -500 and leaves the limit as it was (its cap is the 64 MiB SCGI content
	// size limit).
	err = b.c.SetXMLRPCLimit(ctx, 3<<30)
	got, _ := b.c.XMLRPCLimit(ctx)
	t.Logf("setting 3 GiB: err=%v, limit now %d", err, got)
	if strings.HasPrefix(b.version, "0.15.") {
		if err != nil || got != 3<<30 {
			t.Errorf("0.15.5 must accept 3 GiB: err=%v, limit now %d", err, got)
		}
	} else {
		var f *xmlrpc.Fault
		if !errors.As(err, &f) || f.Code != -500 || !strings.Contains(f.Message, "cannot exceed the SCGI content size limit") || got != orig {
			t.Errorf("0.16.28 must refuse 3 GiB with fault -500 and keep %d: err=%v, limit now %d", orig, err, got)
		}
	}
	if err := b.c.SetXMLRPCLimit(ctx, 512<<10); err != nil {
		t.Fatal(err)
	}

	file := bigTorrent("many-pieces", 600<<10)
	hash := func() string {
		h, _, err := torrentfile.InfoHash(file)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}()
	t.Cleanup(func() { b.callErr("d.erase", hash) })
	t.Logf("the torrent file is %d bytes; its load request is about %d", len(file), requestSize(int64(len(file))))

	// Over the limit (512 KiB, the old default): refused. Record how.
	err = b.c.LoadRaw(ctx, file, false, "")
	t.Logf("a request over the limit: %T %v", err, err)
	if err == nil {
		t.Fatal("a request over the limit was accepted")
	}
	var fault *xmlrpc.Fault
	if !errors.As(err, &fault) || fault.Code != -509 {
		t.Errorf("the refusal is %T %v, want fault -509 (the connection is not dropped)", err, err)
	}
	if _, found := b.find(t, hash); found {
		t.Error("the refused torrent was loaded anyway")
	}

	// Raised the way add.go raises it: loads.
	if err := b.c.SetXMLRPCLimit(ctx, neededLimit(int64(len(file)))); err != nil {
		t.Fatal(err)
	}
	if err := b.c.LoadRaw(ctx, file, false, ""); err != nil {
		t.Fatalf("LoadRaw after raising the limit: %v", err)
	}
	b.waitFor(t, hash, "the big torrent", func(client.Torrent) bool { return true })
}

// Speed limits: set in KiB, read back in bytes, 0 for none, and the largest
// value Agos lets through.
func TestSpeedLimits(t *testing.T) {
	b, ctx := theBox, context.Background()
	down, up, err := b.c.SpeedLimits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("limits start at %d down, %d up", down, up)
	t.Cleanup(func() { b.c.SetSpeedLimits(ctx, down/1024, up/1024) })
	for _, c := range [][2]int64{{500, 250}, {1_000_000, 1_000_000}, {0, 0}} {
		if err := b.c.SetSpeedLimits(ctx, c[0], c[1]); err != nil {
			t.Fatalf("SetSpeedLimits(%d, %d): %v", c[0], c[1], err)
		}
		d, u, err := b.c.SpeedLimits(ctx)
		if err != nil || d != c[0]*1024 || u != c[1]*1024 {
			t.Errorf("after setting %d and %d KiB the limits read %d and %d bytes, %v", c[0], c[1], d, u, err)
		}
	}
}

func TestPIDIsRtorrentsProcess(t *testing.T) {
	b, ctx := theBox, context.Background()
	first, err := b.c.PID(ctx)
	if err != nil || first <= 0 {
		t.Fatalf("PID: %d, %v", first, err)
	}
	if again, err := b.c.PID(ctx); err != nil || again != first {
		t.Errorf("PID read %d, then %d, %v: it must hold while rtorrent runs", first, again, err)
	}
}
