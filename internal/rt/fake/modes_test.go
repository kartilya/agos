package fake_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/xmlrpc"
)

func client(t *testing.T, srv *fake.Server, timeout time.Duration) *rt.Client {
	network, addr := srv.Addr()
	return rt.New(&scgi.Transport{Network: network, Address: addr, Timeout: timeout})
}

// Like rtorrent (checked on 0.15.5 and 0.16.28), the fake does not refuse
// d.directory.set on an open download: it stops and closes it.
func TestFakeDirectorySetClosesAnOpenDownload(t *testing.T) {
	srv := fake.New(t)
	c := client(t, srv, 2*time.Second)
	ctx := context.Background()
	for _, stopFirst := range []bool{false, true} {
		srv.Add(fake.T{Hash: "H1", Name: "a", Directory: "/d", BasePath: "/d/a", Active: true})
		if stopFirst {
			network, addr := srv.Addr()
			tr := &scgi.Transport{Network: network, Address: addr, Timeout: 2 * time.Second}
			if _, err := tr.Call(ctx, "d.stop", "H1"); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.SetDirectory(ctx, "H1", "/e"); err != nil {
			t.Fatalf("stopFirst=%v: %v", stopFirst, err)
		}
		got, _ := srv.Torrent("H1")
		if got.Directory != "/e" || got.Open || got.Active {
			t.Errorf("stopFirst=%v: %+v", stopFirst, got)
		}
	}
}

// DropBefore: the call is logged but never runs, and never answers.
func TestFakeDropBeforeTimesOutWithoutRunningTheCall(t *testing.T) {
	srv := fake.New(t)
	c := client(t, srv, 100*time.Millisecond)
	srv.Add(fake.T{Hash: "H1", Name: "a", Directory: "/d", BasePath: "/d/a", Active: true})
	srv.DropBefore("d.stop", 1)
	ctx := context.Background()
	if err := c.Stop(ctx, "H1"); !errors.Is(err, scgi.ErrTimeout) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if got, _ := srv.Torrent("H1"); !got.Active {
		t.Fatal("the dropped call ran")
	}
	if err := c.Stop(ctx, "H1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := srv.Torrent("H1"); got.Active {
		t.Error("the second call did not run")
	}
}

// Only the sh script CopyTree sends is accepted for a background copy; the
// bare cp form is a fault, and so is any other script text.
func TestFakeAcceptsOnlyTheMarkerCopyShape(t *testing.T) {
	srv := fake.New(t)
	network, addr := srv.Addr()
	tr := &scgi.Transport{Network: network, Address: addr, Timeout: 5 * time.Second}
	srv.FS.WriteFile("/data/a", 1)
	ctx := context.Background()
	for _, args := range [][]any{
		{"", "cp", "-a", "--", "/data/a", "/data/b"},
		{"", "sh", "-c", `cp -a -- "$1" "$2"`, "agos", "/data/a", "/data/b", "/data/m"},
		{"", "sh", "-c", `cp -a -- /data/a /data/b && : > /data/m`},
		{"", "sh", "-c", `cp -a -- "$1" "$2" && : > "$3"`, "x", "/data/a", "/data/b", "/data/m"},
	} {
		_, err := tr.Call(ctx, "execute.throw.bg", args...)
		var f *xmlrpc.Fault
		if !errors.As(err, &f) {
			t.Errorf("%q: err = %v, want a fault", args, err)
		}
	}
	srv.FS.WaitCopies()
	if srv.FS.Exists("/data/b") {
		t.Error("a refused command ran")
	}
}

func TestFakeFindmntShowsABindMountOnTheSameDevice(t *testing.T) {
	srv := fake.New(t)
	c := client(t, srv, 2*time.Second)
	srv.FS.Mount("/", 7)
	srv.FS.Mount("/bind", 7) // a bind mount of a directory on the root's own disk
	srv.FS.WriteFile("/data/f", 1)
	srv.FS.WriteFile("/bind/g", 1)
	ctx := context.Background()
	a, err1 := c.MountTarget(ctx, "/data/f")
	b, err2 := c.MountTarget(ctx, "/bind/g")
	if err1 != nil || err2 != nil || a != "/" || b != "/bind" {
		t.Fatalf("targets %q %q (%v, %v)", a, b, err1, err2)
	}
	da, _ := c.Device(ctx, "/data/f")
	db, _ := c.Device(ctx, "/bind/g")
	if da != db {
		t.Error("the bind mount should share the device")
	}
	if same, err := c.SameFilesystem(ctx, "/data", "/bind"); err != nil || same {
		t.Errorf("SameFilesystem = %v, %v; want false", same, err)
	}
}

func TestFakeFindmntNotInstalled(t *testing.T) {
	srv := fake.New(t)
	c := client(t, srv, 2*time.Second)
	srv.FS.WriteFile("/data/f", 1)
	srv.FS.SetFindmntMissing(true)
	if _, err := c.MountTarget(context.Background(), "/data/f"); !errors.Is(err, rt.ErrCantTell) {
		t.Errorf("err = %v, want ErrCantTell", err)
	}
}

// A download never opened has no d.base_path; a closed one keeps the value
// from its last open, which goes stale after d.directory.set.
func TestFakeBasePathIsStaleWhileClosed(t *testing.T) {
	srv := fake.New(t)
	c := client(t, srv, 2*time.Second)
	srv.Add(fake.T{Hash: "N", Name: "n", Directory: "/d", BasePath: "/d/n"})
	srv.Add(fake.T{Hash: "H1", Name: "a", Directory: "/d", BasePath: "/d/a", Active: true})
	ctx := context.Background()
	base := func(h string) string {
		list, err := c.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if x.Hash == h {
				return x.BasePath
			}
		}
		t.Fatalf("%s not listed", h)
		return ""
	}
	if got := base("N"); got != "" {
		t.Errorf("never opened: %q", got)
	}
	if got := base("H1"); got != "/d/a" {
		t.Errorf("open: %q", got)
	}
	c.Stop(ctx, "H1")
	if got := base("H1"); got != "/d/a" {
		t.Errorf("closed: %q", got)
	}
	if err := c.SetDirectory(ctx, "H1", "/e"); err != nil {
		t.Fatal(err)
	}
	list, _ := c.List(ctx)
	for _, x := range list {
		if x.Hash == "H1" && (x.BasePath != "/d/a" || x.DataPath() != "/e/a") {
			t.Errorf("after set: base %q data %q", x.BasePath, x.DataPath())
		}
	}
	c.Start(ctx, "H1")
	if got := base("H1"); got != "/e/a" {
		t.Errorf("after start: %q", got)
	}
}

// Mirrors the contract test TestDirectorySetOnAnOpenDownload: after
// d.directory.set on an active download it is closed but still wanted started,
// so a bare d.start does nothing; the mover's stop first clears that.
func TestFakeBareStartAfterDirectorySetDoesNothing(t *testing.T) {
	srv := fake.New(t)
	c := client(t, srv, 2*time.Second)
	ctx := context.Background()
	srv.Add(fake.T{Hash: "H1", Name: "a", Directory: "/d", BasePath: "/d/a", Complete: true, Active: true})
	if err := c.SetDirectory(ctx, "H1", "/e"); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx, "H1"); err != nil {
		t.Fatal(err)
	}
	got, _ := srv.Torrent("H1")
	if got.Active || got.Open || !got.Wanted {
		t.Fatalf("a bare start after directory.set: %+v, want closed, inactive and still wanted", got)
	}
	// stop, close, set, start works.
	if err := c.Stop(ctx, "H1"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetDirectory(ctx, "H1", "/f"); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx, "H1"); err != nil {
		t.Fatal(err)
	}
	got, _ = srv.Torrent("H1")
	if !got.Active || !got.Open || got.Directory != "/f" {
		t.Errorf("after stop, set, start: %+v", got)
	}
}
