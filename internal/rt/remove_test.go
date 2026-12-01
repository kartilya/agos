package rt

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt/fake"
)

// removeRig is a client that knows its default folder, with a fake rtorrent
// holding the torrents and a lister that reports the same ones.
func removeRig(t *testing.T, ts ...client.Torrent) (*Client, *fake.Server) {
	t.Helper()
	c, srv := newClient(t)
	srv.SetDefaultDir("/data/dl")
	c.ProtectDefault("/data/dl")
	for _, x := range ts {
		srv.Add(fake.T{Hash: x.Hash, Name: x.Name, Directory: x.Dir, BasePath: x.BasePath, Multi: x.Multi, Active: x.Active})
	}
	c.SetLister(func() []client.Torrent { return ts })
	return c, srv
}

func show() client.Torrent {
	return client.Torrent{Hash: "H1", Name: "Show", Dir: "/data/dl", BasePath: "/data/dl/Show", Active: true}
}

func refusal(t *testing.T, err error, want string) {
	t.Helper()
	var u client.UserText
	if !errors.As(err, &u) || u.UserText() != want {
		t.Errorf("err = %v, want the sentence %q", err, want)
	}
}

func TestRemoveRefusesAnUnknownPath(t *testing.T) {
	x := show()
	x.BasePath, x.Dir = "", ""
	c, _ := removeRig(t, x)
	refusal(t, c.Remove(bg, "H1", true), `Agos won't delete the files of "Show": rtorrent doesn't say where they are.`)
}

func TestRemoveRefusesAPathNotNamedAfterTheTorrent(t *testing.T) {
	x := show()
	x.BasePath = "/data/dl/Other"
	c, _ := removeRig(t, x)
	refusal(t, c.Remove(bg, "H1", true), `Agos won't delete the files of "Show": rtorrent says they are /data/dl/Other, which isn't named after the torrent, so it may hold other files. Nothing was removed; the files are still at /data/dl/Other.`)
}

func TestRemoveRefusesASharedFolder(t *testing.T) {
	o := client.Torrent{Hash: "H2", Name: "Other", Dir: "/data/dl/Show", BasePath: "/data/dl/Show/inner", Active: true}
	c, srv := removeRig(t, show(), o)
	refusal(t, c.Remove(bg, "H1", true), "Other torrents keep files in the same folder, so Agos won't delete it. Remove the torrent without its data.")
	if _, ok := srv.Torrent("H1"); !ok {
		t.Error("the torrent was erased")
	}
}

func TestRemoveRefusesAProtectedPath(t *testing.T) {
	c, _ := removeRig(t, show())
	c.Protect("/data/dl/Show")
	refusal(t, c.Remove(bg, "H1", true), `Agos won't delete the files of "Show": that location is a folder Agos never deletes.`)
}

func TestRemoveRefusesUntilTheDefaultFolderIsKnown(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", Name: "Show", Directory: "/data/dl", BasePath: "/data/dl/Show", Active: true})
	x := show()
	c.SetLister(func() []client.Torrent { return []client.Torrent{x} })
	refusal(t, c.Remove(bg, "H1", true), "Agos hasn't finished starting; try again in a moment.")
}

func TestRemoveWithDataWithoutAListerRefuses(t *testing.T) {
	c, srv := newClient(t)
	c.ProtectDefault("/data/dl")
	srv.Add(fake.T{Hash: "H1", Name: "Show", Directory: "/data/dl", BasePath: "/data/dl/Show"})
	if err := c.Remove(bg, "H1", true); err == nil {
		t.Fatal("removed with data although it could not check for shared folders")
	}
	if _, ok := srv.Torrent("H1"); !ok {
		t.Error("the torrent was erased")
	}
}

func TestRemoveWithoutDataErasesOnly(t *testing.T) {
	c, srv := removeRig(t, show())
	srv.FS.MkdirAll("/data/dl/Show")
	if err := c.Remove(bg, "H1", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := srv.Torrent("H1"); ok {
		t.Error("the torrent is still there")
	}
	if !srv.FS.Exists("/data/dl/Show") {
		t.Error("the files were deleted")
	}
	got := srv.Calls()
	if !slices.Equal(got, []string{"d.stop", "d.close", "d.erase"}) {
		t.Errorf("calls = %v", got)
	}
}

func TestRemoveWithDataErasesThenRemovesTheTree(t *testing.T) {
	c, srv := removeRig(t, show())
	srv.FS.MkdirAll("/data/dl/Show")
	if err := c.Remove(bg, "H1", true); err != nil {
		t.Fatal(err)
	}
	if srv.FS.Exists("/data/dl/Show") {
		t.Error("the files remain")
	}
	var order []string
	for _, m := range srv.Calls() {
		switch m {
		case "d.stop", "d.erase", "execute.throw":
			order = append(order, m)
		}
	}
	if !slices.Equal(order, []string{"d.stop", "d.erase", "execute.throw"}) {
		t.Errorf("order = %v", order)
	}
}

func TestTorrentFileIsReadOnlyWhenNamedAfterTheHash(t *testing.T) {
	c, srv := newClient(t)
	dir := t.TempDir()
	srv.SetSessionPath(dir)
	srv.Add(fake.T{Hash: "ABC"})
	if _, err := c.TorrentFile(bg, "ABC"); !errors.Is(err, ErrNoTorrentFile) {
		t.Errorf("missing file: %v", err)
	}
	if err := writeFile(dir+"/ABC.torrent", "d4:infoe"); err != nil {
		t.Fatal(err)
	}
	b, err := c.TorrentFile(bg, "ABC")
	if err != nil || string(b) != "d4:infoe" {
		t.Errorf("got %q, %v", b, err)
	}
}

func writeFile(p, s string) error { return os.WriteFile(p, []byte(s), 0o600) }

// A torrent that shares the folder and is in rtorrent's list, but not yet in
// the lister's snapshot, still stops the removal.
func TestRemoveUsesTheFreshListForTheSharedFolderCheck(t *testing.T) {
	x := show()
	o := client.Torrent{Hash: "H2", Name: "Other", Dir: "/data/dl/Show", BasePath: "/data/dl/Show/inner", Active: true}
	c, srv := removeRig(t, x)
	srv.Add(fake.T{Hash: o.Hash, Name: o.Name, Directory: o.Dir, BasePath: o.BasePath, Active: true})
	srv.FS.MkdirAll("/data/dl/Show")
	err := c.Remove(bg, "H1", true) // the lister knows only H1
	if err == nil || !strings.Contains(err.Error(), "Other torrents keep files in the same folder, so Agos won't delete it. Remove the torrent without its data.") {
		t.Fatalf("err = %v", err)
	}
	if !srv.FS.Exists("/data/dl/Show") {
		t.Error("the shared folder was deleted")
	}
}

func TestPlanRemoveWithDataWithoutAListerRefusesBeforeTheErase(t *testing.T) {
	c, srv := newClient(t)
	c.ProtectDefault("/data/dl")
	x := show()
	srv.Add(fake.T{Hash: "H1", Name: "Show", Directory: "/data/dl", BasePath: "/data/dl/Show", Active: true})
	plan, err := c.PlanRemove(x, true, []client.Torrent{x})
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Run(bg); err == nil {
		t.Fatal("ran with no way to list")
	}
	if _, ok := srv.Torrent("H1"); !ok {
		t.Error("the torrent was erased")
	}
}
