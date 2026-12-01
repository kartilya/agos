package mover

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"getagos.app/agos/internal/rt/fake"
)

// A move the mover refuses by itself is said once: Sweeps at every start and
// every Enable meet the same torrent again, and repeating the same reason
// each time would bury the activity list.
func TestAnAutoMoveRefusalIsWrittenOncePerReason(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	// H2's file sits inside H1's folder, so moving H1 would take H2's file.
	r.add("H1", "Show", "TV", dl, true)
	r.add("H2", "ep1.mkv", "", dl+"/Show", false, func(x *fake.T) {
		x.Directory = dl + "/Show"
		x.BasePath = dl + "/Show/ep1.mkv"
	})
	r.m.Sweep()
	r.idle()
	if err := r.m.Enable(); err != nil {
		t.Fatal(err)
	}
	r.idle()
	// A restart: a new mover over the same database.
	m2 := New(r.rtc, r.st, r.q, r.db, WithClock(r.clock.Now), WithPoll(2*time.Millisecond, 40),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	m2.Sweep()
	r.idle()
	if r.calls("d.stop") != 0 {
		t.Fatal("it was moved")
	}
	got := r.activity("move_failed")
	if len(got) != 1 {
		t.Errorf("%d move_failed activities, want 1: %+v", len(got), got)
	}
	if len(r.problems()) != 1 {
		t.Errorf("problems = %+v", r.problems())
	}
}

// The same torrent refused for another reason is said again.
func TestAnAutoMoveRefusedForANewReasonIsWrittenAgain(t *testing.T) {
	r := newRig(t)
	r.fake.FS.MkdirAll("/media/TV")
	r.enable("/media", nil)
	r.add("H1", "Show", "TV", dl, true)
	r.add("H2", "ep1.mkv", "", dl+"/Show", false, func(x *fake.T) {
		x.Directory = dl + "/Show"
		x.BasePath = dl + "/Show/ep1.mkv"
	})
	r.m.Sweep()
	r.idle()
	// Another reason is on record in between.
	tor, _ := r.st.Get("H1")
	r.m.problem(tor, "Something else.")
	r.m.Sweep()
	r.idle()
	if got := r.activity("move_failed"); len(got) != 3 {
		t.Errorf("%d move_failed activities, want 3 (shared, something else, shared): %+v", len(got), got)
	}
}
