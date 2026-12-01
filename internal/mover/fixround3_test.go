package mover

import (
	"errors"
	"strings"
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

var errTest = errors.New("fault: rm failed")

const neutral = "check which is complete before removing either"

func onlyProblem(t *testing.T, r *rig) string {
	t.Helper()
	p := r.problems()
	if len(p) != 1 {
		t.Fatalf("problems = %+v", p)
	}
	return p[0].Reason
}

// Item 1: a same-name item that lands in dest during the copy is someone
// else's. The text must not call it a copy or tell the person to remove it,
// and the two sentences are joined with punctuation.
func TestAForeignItemAtTheDestinationIsNeverCalledACopy(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.fake.FS.SetCopyHook(func(src, dst string) error { r.fake.FS.WriteFile("/vault/TV/a.mkv", 5); return nil })
	r.finished("H1")
	if !r.fake.FS.Exists("/vault/TV/a.mkv") || !r.fake.FS.Exists(dl+"/a.mkv") {
		t.Fatal("something was deleted")
	}
	reason := onlyProblem(t, r)
	if strings.Contains(reason, "A copy of the files") || !strings.Contains(reason, neutral) ||
		!strings.Contains(reason, dl+"/a.mkv") || !strings.Contains(reason, "/vault/TV/a.mkv") {
		t.Errorf("reason = %q", reason)
	}
	if strings.Contains(reason, "there A ") || !strings.Contains(reason, "already there.") {
		t.Errorf("sentences are joined without punctuation: %q", reason)
	}
}

// Item 1, recovery: no row's leftover is ever called a copy or the original.
func TestRecoveryWithFilesInBothPlacesUsesNeutralWords(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  string // where the torrent points
	}{{"torrent at the original", dl}, {"torrent at the destination", "/vault/TV"}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.fake.FS.MkdirAll("/vault/TV")
			r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) {
				x.Active = false
				x.Directory = tc.dir
			})
			r.fake.FS.WriteFile("/vault/TV/a.mkv", 300)
			r.db.Set("moving:H1", `{"active":false,"src":"/data/dl/a.mkv","dest":"/vault/TV"}`)
			r.m.Sweep()
			r.idle()
			reason := onlyProblem(t, r)
			if !strings.Contains(reason, neutral) || strings.Contains(reason, "A copy of the files") || strings.Contains(reason, "original is still") {
				t.Errorf("reason = %q", reason)
			}
			if !r.fake.FS.Exists("/vault/TV/a.mkv") || !r.fake.FS.Exists(dl+"/a.mkv") {
				t.Error("a file was deleted")
			}
		})
	}
}

// Item 1: when this run verified the copy, it may say so.
func TestARunsOwnVerifiedCopyIsCalledTheOriginalLeftBehind(t *testing.T) {
	r, _, l := giveUpRig(t)
	r.fake.FS.MkdirAll("/vault/TV")
	r.enable("/vault", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	l.setDirAfter = true
	r.finished("H1")
	if reason := onlyProblem(t, r); !strings.Contains(reason, "The original is still at "+dl+"/a.mkv") {
		t.Errorf("reason = %q", reason)
	}
}

// Item 2: a torrent removed in another client is not "started again".
func TestGiveUpForATorrentThatIsGoneSaysSo(t *testing.T) {
	r, _, l := giveUpRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.add("H2", "other", "", "/data/elsewhere", false) // the list must not shrink to nothing
	l.renameAfter = func(src, dst string) { r.fake.Remove("H1"); r.poll() }
	updates, cancel := r.q.Subscribe()
	defer cancel()
	r.finished("H1")
	var msg string
	for len(updates) > 0 {
		if u := <-updates; u.Error != "" {
			msg = u.Error
		}
	}
	if !strings.Contains(msg, "no longer in rtorrent") || strings.Contains(msg, "started again") || strings.Contains(msg, "Nothing was moved") {
		t.Errorf("message = %q", msg)
	}
	// A move that ends failed is always waiting for the person, even when the
	// torrent is gone from rtorrent: the notice says where the files are.
	p := r.problems()
	if len(p) != 1 || !strings.Contains(p[0].Reason, "no longer in rtorrent") || !strings.Contains(p[0].Reason, "/media/TV/a.mkv") {
		t.Errorf("problems = %+v", p)
	}
}

// Item 3: a leftover folder of a row whose torrent is gone keeps the row and
// is reported once.
func TestRecoveryForAGoneTorrentKeepsTheRowWhenTheLeftoverStays(t *testing.T) {
	h := &hiccup{}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { h.RT = c; return h }})
	r.fake.FS.MkdirAll("/vault/TV")
	r.add("H2", "other", "", "/data/elsewhere", false)
	r.fake.FS.WriteFile("/vault/TV/.agos-moving-H1/a.mkv", 3)
	r.db.Set("moving:H1", `{"active":true,"src":"/data/dl/a.mkv","dest":"/vault/TV"}`)
	h.removeFn = func(p string) error { return errTest }
	r.m.Sweep()
	r.idle()
	// H1 counts as gone only after three lists without it (idle polled once).
	r.poll()
	r.poll() // the third: a Sweep is queued
	r.idle()
	r.m.Sweep()
	r.idle()
	if _, ok, _ := r.db.Get("moving:H1"); !ok {
		t.Error("the row was deleted although the leftover stays")
	}
	p := r.problems()
	if len(p) != 1 || !strings.Contains(p[0].Reason, "/vault/TV/.agos-moving-H1") {
		t.Fatalf("problems = %+v", p)
	}
	if len(r.activity("move_failed")) != 1 {
		t.Error("recorded again")
	}
	h.removeFn = nil
	r.m.Sweep()
	r.idle()
	if _, ok, _ := r.db.Get("moving:H1"); ok {
		t.Error("the row stayed after the leftover could be removed")
	}
}

// Item 4: the move is done, only the leftover folder stays: the outcome is
// recorded and the problem says only that.
func TestRecoveryThatFinishedButCannotRemoveTheLeftoverRecordsTheMove(t *testing.T) {
	h := &hiccup{}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { h.RT = c; return h }})
	r.fake.FS.MkdirAll("/media/TV")
	r.add("H1", "a.mkv", "TV", dl, false, func(x *fake.T) { x.Active = false })
	r.fake.FS.Rename(dl+"/a.mkv", "/media/TV/a.mkv")
	r.fake.FS.WriteFile("/media/TV/.agos-moving-H1/x", 1)
	r.db.Set("moving:H1", `{"active":true,"src":"/data/dl/a.mkv","dest":"/media/TV"}`)
	h.removeFn = func(p string) error { return errTest }
	r.m.Sweep()
	r.idle()
	r.m.Sweep()
	r.idle()
	if got := r.tor("H1"); !got.Active || got.Directory != "/media/TV" {
		t.Errorf("%+v", got)
	}
	if n := len(r.activity("moved")); n != 1 {
		t.Errorf("moved activity = %d", n)
	}
	reason := onlyProblem(t, r)
	if strings.Contains(reason, "cut short isn't finished") || !strings.Contains(reason, "/media/TV/.agos-moving-H1") {
		t.Errorf("reason = %q", reason)
	}
}

// Item 5: rtorrent's d.directory.set appends d.name, so a folder whose name
// differs from the torrent's would be pointed at the wrong place.
func TestAMultiFileTorrentWithARenamedFolderIsRefused(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "Show", "", dl, true, func(x *fake.T) {
		x.Directory = dl + "/Renamed"
		x.BasePath = dl + "/Renamed"
	})
	r.fake.FS.WriteFile(dl+"/Renamed/ep1.mkv", 10)
	tor, _ := r.st.Get("H1")
	if Eligible(tor, dl, r.m.Settings()) {
		t.Error("Eligible is true for a renamed folder")
	}
	if _, err := r.m.Relabel("H1", "TV"); err != nil {
		t.Fatal(err)
	}
	r.idle()
	if r.calls("d.stop") != 0 || !r.fake.FS.Exists(dl+"/Renamed/ep1.mkv") {
		t.Error("it was moved")
	}
	if reason := onlyProblem(t, r); !strings.Contains(reason, "folder was renamed") {
		t.Errorf("reason = %q", reason)
	}
}

// A move that fails in run() while the torrent leaves rtorrent says so in
// plain words, as well as where the files are.
func TestFailedMoveForAGoneTorrentSaysItLeftRtorrent(t *testing.T) {
	l := &lost{}
	r := newRig(t, rigOpt{wrap: func(c RT) RT { l.RT = c; return l }})
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "a.mkv", "TV", dl, false)
	r.add("H2", "other", "", "/data/elsewhere", false) // the list must not shrink to nothing
	l.setDirErr = func() error { r.fake.Remove("H1"); r.poll(); return errTest }
	r.finished("H1")
	reason := onlyProblem(t, r)
	if !strings.Contains(reason, "The torrent is no longer in rtorrent") {
		t.Errorf("reason does not say the torrent left rtorrent: %q", reason)
	}
}
