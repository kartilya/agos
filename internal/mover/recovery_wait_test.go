package mover

import (
	"strings"
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

// crashRow leaves what a cross-disk move of H1 (a.mkv, stopped, was running)
// cut short by a crash leaves: the data still in the download folder, a
// half-made copy and the row.
func (r *rig) crashRow() {
	r.t.Helper()
	r.fake.FS.MkdirAll("/vault/TV")
	r.fake.FS.WriteFile(dl+"/a.mkv", 300)
	r.fake.FS.WriteFile("/vault/TV/.agos-moving-H1/a.mkv", 12)
	if err := r.db.Set("moving:H1", `{"active":true,"src":"/data/dl/a.mkv","dest":"/vault/TV"}`); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) rowThere() bool {
	_, ok, _ := r.db.Get("moving:H1")
	return ok
}

// I5: rtorrent can answer before it has loaded its session. An empty list
// says nothing about the crash rows: they are kept, and recovery runs once
// the torrent shows up.
func TestAnEmptyListKeepsCrashRowsAndRecoveryRunsWhenTheTorrentAppears(t *testing.T) {
	r := newRig(t)
	r.crashRow()
	r.poll() // rtorrent has listed nothing yet
	r.m.Sweep()
	r.idle()
	if !r.rowThere() || !r.fake.FS.Exists("/vault/TV/.agos-moving-H1") {
		t.Fatal("an empty list dropped the row or the half-made copy")
	}
	if n := len(r.activity("move_failed")); n != 0 {
		t.Errorf("%d notices for a torrent that may only be loading", n)
	}
	// The session has loaded.
	r.fake.Add(fake.T{Hash: "H1", Name: "a.mkv", Directory: dl, BasePath: dl + "/a.mkv", Complete: true, Size: 300, Done: 300})
	r.poll()
	r.idle()
	if r.rowThere() || r.fake.FS.Exists("/vault/TV/.agos-moving-H1") {
		t.Error("recovery did not run once the torrent appeared")
	}
	if got := r.tor("H1"); !got.Active || got.Directory != dl {
		t.Errorf("H1 was not started again where its files are: %+v", got)
	}
}

// I5: a torrent missing from three lists in a row that do list other torrents
// is gone; its row and half-made copy go, with a notice.
func TestACrashRowIsDroppedOnlyAfterThreeNonEmptyListsWithoutTheTorrent(t *testing.T) {
	r := newRig(t)
	r.add("H2", "other.mkv", "", "/data/elsewhere", false)
	r.crashRow()
	r.m.Sweep()
	r.idle() // its poll is the first list without H1
	for i := 2; i <= 3; i++ {
		if !r.rowThere() || !r.fake.FS.Exists("/vault/TV/.agos-moving-H1") {
			t.Fatalf("dropped after %d lists", i-1)
		}
		r.poll()
	}
	r.idle()
	if r.rowThere() || r.fake.FS.Exists("/vault/TV/.agos-moving-H1") {
		t.Fatal("still there after three lists without the torrent")
	}
	if !r.fake.FS.Exists(dl + "/a.mkv") {
		t.Error("the data itself was touched")
	}
	a := r.activity("move_failed")
	if len(a) != 1 || !strings.Contains(a[0].Detail, "no longer in rtorrent") || !strings.Contains(a[0].Detail, "/data/dl/a.mkv") {
		t.Errorf("notice = %+v", a)
	}
}

// A torrent that comes back before the third list resets the count.
func TestATorrentThatComesBackIsRecoveredNotDropped(t *testing.T) {
	r := newRig(t)
	r.add("H2", "other.mkv", "", "/data/elsewhere", false)
	r.crashRow()
	r.m.Sweep()
	r.idle()
	r.poll()
	r.fake.Add(fake.T{Hash: "H1", Name: "a.mkv", Directory: dl, BasePath: dl + "/a.mkv", Complete: true, Size: 300, Done: 300})
	r.poll()
	r.idle()
	if r.rowThere() {
		t.Error("the row is still there after the torrent came back")
	}
	if got := r.tor("H1"); !got.Active {
		t.Error("H1 was not recovered")
	}
	if n := len(r.activity("move_failed")); n != 0 {
		t.Errorf("%d notices", n)
	}
}

// The start-up sweep also queues what finished while Agos was not running.
// If rtorrent listed nothing yet, it runs again once it lists something.
func TestASweepThatSawAnEmptyListRunsAgainWhenTheListArrives(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.poll() // empty
	r.m.Sweep()
	r.idle()
	r.fake.FS.WriteFile(dl+"/a.mkv", 300)
	r.fake.Add(fake.T{Hash: "H1", Name: "a.mkv", Directory: dl, BasePath: dl + "/a.mkv", Complete: true, Active: true, Size: 300, Done: 300, Custom: map[string]string{"1": "TV"}})
	r.poll()
	r.idle()
	if !r.fake.FS.Exists("/media/TV/a.mkv") {
		t.Error("what was waiting did not move once rtorrent listed it")
	}
}
