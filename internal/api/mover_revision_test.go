package api

import (
	"reflect"
	"testing"

	"getagos.app/agos/internal/mover"
)

// moverRevision reads the revision the settings page would build a save from.
func (e *env) moverRevision() int64 {
	e.t.Helper()
	var got struct{ Revision *int64 }
	r := e.do("GET", "/api/mover", nil)
	r.json(e.t, &got)
	if r.status != 200 || got.Revision == nil {
		e.t.Fatalf("GET /api/mover gave no revision: %d %s", r.status, r.body)
	}
	return *got.Revision
}

// putMover sends a save built from the settings as they are now.
func (e *env) putMover(b map[string]any) *resp {
	e.t.Helper()
	b["revision"] = e.moverRevision()
	return e.do("PUT", "/api/mover", b)
}

func TestAMoverSaveWithoutARevisionIsRefused(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.mover.Sweep()
	e.settle()
	before := e.mover.Settings()
	r := e.do("PUT", "/api/mover", map[string]any{"base": "/media"})
	if r.status != 400 {
		t.Errorf("no revision: %d %s", r.status, r.body)
	}
	if !reflect.DeepEqual(e.mover.Settings(), before) {
		t.Errorf("settings changed: %+v", e.mover.Settings())
	}
}

// The reviewer's case: a folder save hangs, the person confirms switching
// on meanwhile, and then the old save lands. It must not undo what was
// confirmed, and it must say what is saved now.
func TestAHungFolderSaveThatLandsAfterAConfirmedEnableIsRefused(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.mover.Sweep()
	e.settle()
	rev := e.moverRevision()
	// The save that hangs was built from rev; the enable, from the same page.
	r := e.do("PUT", "/api/mover", map[string]any{"enabled": true, "base": "/media", "confirmCount": 0, "revision": rev})
	if r.status != 200 {
		t.Fatalf("enable: %d %s", r.status, r.body)
	}
	e.settle()
	want := e.mover.Settings()
	r = e.do("PUT", "/api/mover", map[string]any{"base": "/elsewhere", "overrides": map[string]string{"TV": "/tv"}, "revision": rev})
	var got struct {
		Error   string
		Stale   bool
		Current *struct {
			Enabled  bool
			Base     string
			Revision int64
		}
	}
	r.json(t, &got)
	if r.status != 409 || !got.Stale || got.Error == "" || got.Current == nil {
		t.Fatalf("stale save: %d %s", r.status, r.body)
	}
	if !got.Current.Enabled || got.Current.Base != "/media" || got.Current.Revision == rev {
		t.Errorf("current = %+v", *got.Current)
	}
	if s := e.mover.Settings(); !reflect.DeepEqual(s, want) {
		t.Errorf("settings changed: %+v, want %+v", s, want)
	}
}

// A stale switch-off or switch-on is refused the same way.
func TestAStaleSwitchIsRefused(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.mover.Sweep()
	e.settle()
	rev := e.moverRevision()
	if r := e.do("PUT", "/api/mover", map[string]any{"base": "/media", "revision": rev}); r.status != 200 {
		t.Fatalf("save: %d %s", r.status, r.body)
	}
	r := e.do("PUT", "/api/mover", map[string]any{"enabled": true, "base": "/other", "confirmCount": 0, "revision": rev})
	if r.status != 409 || !reflect.DeepEqual(e.mover.Settings(), mover.Settings{Base: "/media", Overrides: map[string]string{}}) {
		t.Errorf("stale enable: %d %s, settings %+v", r.status, r.body, e.mover.Settings())
	}
}

// Every accepted save gives a new revision, so the next one is built from it.
func TestEachAcceptedSaveGivesANewRevision(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.mover.Sweep()
	e.settle()
	seen := map[int64]bool{e.moverRevision(): true}
	for _, b := range []map[string]any{
		{"base": "/media"},
		{"enabled": true, "base": "/media", "confirmCount": 0},
		{"enabled": false, "base": "/media"},
	} {
		r := e.putMover(b)
		var got struct{ Revision int64 }
		r.json(t, &got)
		if r.status != 200 || seen[got.Revision] {
			t.Fatalf("%v: %d %s", b, r.status, r.body)
		}
		seen[got.Revision] = true
	}
}
