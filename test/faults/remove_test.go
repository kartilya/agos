package faults

import (
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt/fake"
)

// A remove with data that waits out a freeze, during which the files are
// moved somewhere else, deletes nothing: Agos looks again just before it acts
// and finds the files are no longer where they were when you asked.
func TestARemoveWithDataQueuedDuringAFreezeDeletesNothingIfTheFilesMoved(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := hashN(1)
	r.seed(h, "One", false)

	r.rt.Stall(6 * time.Second)
	r.obs.until(10*time.Second, "the banner (rtorrent not answering)", func(v *view) bool { return !v.rtOK })
	ids := r.act("remove", []string{h}, map[string]any{"withData": true})
	// Meanwhile something else moves the files and points the torrent at them.
	if err := r.rt.FS.Rename(downloads+"/One", library+"/One"); err != nil {
		t.Fatal(err)
	}
	r.rt.Set(h, func(x *fake.T) { x.Directory, x.BasePath = library, library+"/One" })

	ups := r.finished(30*time.Second, ids...)
	a := ups[ids[0]]
	if a.State != queue.StateFailed || !strings.Contains(a.Error, "deleted nothing") || !strings.Contains(a.Error, library+"/One") {
		t.Errorf("action ended %s: %q", a.State, a.Error)
	}
	if _, here := r.rt.Torrent(h); !here {
		t.Error("the torrent was removed")
	}
	if !r.rt.FS.Exists(library + "/One") {
		t.Error("the moved files were deleted")
	}
	for _, c := range r.rt.Calls() {
		if c == "d.erase" || c == "execute.throw" {
			t.Errorf("rtorrent was asked to %s", c)
		}
	}
}
