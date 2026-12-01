package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/scgi"
)

// removeWithData posts a remove-with-data of H1 and says whether it was refused
// before anything was queued.
func (e *env) removeRefused(t *testing.T) (refused bool, text string) {
	t.Helper()
	check := e.noQueueTraffic()
	r := e.do("POST", "/api/actions", map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
	if r.status == 202 {
		return false, ""
	}
	check()
	return true, r.errText(t)
}

// C1: the data path must be named after the torrent, or Agos could delete a
// folder that holds files the torrent never had.
func TestRemoveWithDataRefusesAFolderNotNamedAfterTheTorrent(t *testing.T) {
	cases := []struct {
		name, tname, dir, base string
		multi, active          bool
	}{
		// d.directory_base.set pointed the torrent at an existing folder.
		{"repointed at a shared folder", "Show.S01", "/data/Movies", "/data/Movies", true, true},
		// Added with the folder but without its name in the path.
		{"added without its name", "Show.S01", "/data/dl/incoming", "", true, false},
		{"a name that differs only by case", "Show.S01", "/data/dl/show.s01", "/data/dl/show.s01", true, true},
		{"a name with a trailing slash", "Show.S01/", "/data/dl/Show.S01", "/data/dl/Show.S01", true, true},
		{"a single file under another name", "a.mkv", "/data/dl", "/data/dl/b.mkv", false, true},
	}
	for _, c := range cases {
		e := newEnv(t)
		e.signIn()
		x := torrent("H1", c.tname)
		x.Directory, x.BasePath, x.Multi, x.Active, x.Open = c.dir, c.base, c.multi, c.active, c.active
		e.add(x)
		files := c.dir
		if !c.multi {
			files = c.base
		}
		e.fake.FS.MkdirAll(c.dir)
		e.fake.FS.WriteFile(c.dir+"/not-the-torrents.txt", 5)
		refused, text := e.removeRefused(t)
		if !refused {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if !strings.Contains(text, "isn't named after the torrent") || !strings.Contains(text, "Nothing was removed") || !strings.Contains(text, "still at "+files) {
			t.Errorf("%s: text = %q", c.name, text)
		}
		if _, ok := e.fake.Torrent("H1"); !ok || !e.fake.FS.Exists(c.dir+"/not-the-torrents.txt") {
			t.Errorf("%s: something was removed", c.name)
		}
	}
}

// The ordinary cases still delete, and a folder written with a trailing slash
// is the same folder.
func TestRemoveWithDataStillDeletesATorrentsOwnFiles(t *testing.T) {
	cases := []struct {
		name, dir, base, files string
		multi                  bool
	}{
		{"a single file", "/data/dl", "/data/dl/a.mkv", "/data/dl/a.mkv", false},
		{"a folder", "/data/dl/a.mkv", "/data/dl/a.mkv", "/data/dl/a.mkv", true},
		{"a folder written with a trailing slash", "/data/dl/a.mkv/", "/data/dl/a.mkv/", "/data/dl/a.mkv", true},
	}
	for _, c := range cases {
		e := newEnv(t)
		e.signIn()
		x := torrent("H1", "a.mkv")
		x.Directory, x.BasePath, x.Multi = c.dir, c.base, c.multi
		e.add(x)
		if c.multi {
			e.fake.FS.WriteFile(c.files+"/e01.mkv", 5)
		} else {
			e.fake.FS.WriteFile(c.files, 5)
		}
		e.fake.FS.WriteFile("/data/dl/keep.txt", 5)
		r, ups := e.postAction(map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
		if r.status != 202 || ups[0].State != queue.StateDone {
			t.Fatalf("%s: %d %s %+v", c.name, r.status, r.body, ups)
		}
		if e.fake.FS.Exists(c.files) || !e.fake.FS.Exists("/data/dl/keep.txt") {
			t.Errorf("%s: wrong files deleted", c.name)
		}
	}
}

// I3: saving the mover's folders protects them, but that is not the default
// download folder being known.
func TestRemoveWithDataWaitsForTheDefaultFolderEvenWithMoverFoldersSaved(t *testing.T) {
	var srvRT *rt.Client
	e := newEnv(t, func(d *Deps) {
		network, address := e0(d)
		srvRT = rt.New(&scgi.Transport{Network: network, Address: address, Timeout: time.Second})
		d.Client = srvRT
		// What mover.New does with saved folders: they are protected, so the
		// list is not empty.
		srvRT.Protect("/media", "/media/TV")
	})
	e.signIn()
	x := torrent("H1", "Show")
	x.Multi, x.Directory, x.BasePath = true, "/data/dl", "/data/dl"
	e.add(x)
	e.fake.FS.MkdirAll("/data/dl")
	refused, text := e.removeRefused(t)
	if !refused || !strings.Contains(text, "hasn't finished starting") {
		t.Errorf("refused=%v %q", refused, text)
	}
	if !e.fake.FS.Exists("/data/dl") {
		t.Error("the default folder was deleted")
	}
	srvRT.ProtectDefault("/data/dl")
	if refused, text := e.removeRefused(t); !refused || strings.Contains(text, "hasn't finished starting") {
		t.Errorf("after the default folder is known: refused=%v %q", refused, text)
	}
}

// I2: a move queued ahead of the remove changes where the files are. The
// remove must see that, delete nothing and keep the torrent.
func TestRemoveWithDataQueuedBehindAMoveDeletesNothing(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.mover.Sweep()
	e.settle()
	e.fake.FS.MkdirAll("/media/TV")
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	e.add(torrent("H1", "a.mkv"))
	srv := &server{deps: Deps{DB: e.db, Client: e.client, Store: e.store, Clock: e.clock.Now, Mover: e.mover}}
	tor, _ := e.store.Get("H1")
	act, err := srv.removeAction(tor, true) // accepted with /data/dl/a.mkv
	if err != nil {
		t.Fatal(err)
	}
	id, err := e.mover.MoveToID("H1", "/media/TV") // ran first
	if err != nil {
		t.Fatal(err)
	}
	if u := e.waitDone(id); u.State != queue.StateDone || !e.fake.FS.Exists("/media/TV/a.mkv") {
		t.Fatalf("move: %+v", u)
	}
	err = act.Do(context.Background())
	if err == nil || !strings.Contains(err.Error(), "/media/TV/a.mkv") || !strings.Contains(err.Error(), "deleted nothing") {
		t.Errorf("err = %v", err)
	}
	if !e.fake.FS.Exists("/media/TV/a.mkv") {
		t.Error("the moved files were deleted")
	}
	if _, ok := e.fake.Torrent("H1"); !ok {
		t.Error("the torrent was erased")
	}
	for _, a := range e.activity("removed") {
		t.Errorf("activity says %q", a.Detail)
	}
}

// I2: a torrent that is already gone when the remove runs has nothing to say
// where its files are: Agos deletes nothing and says so.
func TestRemoveWithDataOfATorrentAlreadyGoneDeletesNothing(t *testing.T) {
	e := newEnv(t)
	e.add(torrent("H1", "Show.S01"))
	e.fake.FS.WriteFile("/data/dl/Show.S01", 100)
	tor, _ := e.store.Get("H1")
	act, err := (&server{deps: Deps{DB: e.db, Client: e.client, Store: e.store, Clock: e.clock.Now}}).removeAction(tor, true)
	if err != nil {
		t.Fatal(err)
	}
	e.fake.Remove("H1") // someone else removed it from rtorrent
	err = act.Do(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no longer in rtorrent") || !strings.Contains(err.Error(), "deleted nothing") {
		t.Errorf("err = %v", err)
	}
	if !e.fake.FS.Exists("/data/dl/Show.S01") {
		t.Error("the files were deleted")
	}
	if a := e.activity("removed"); len(a) != 0 {
		t.Errorf("activity = %+v", a)
	}
	for _, m := range e.fake.Calls() {
		if strings.HasPrefix(m, "execute") {
			t.Errorf("rtorrent was asked to %s", m)
		}
	}
}
