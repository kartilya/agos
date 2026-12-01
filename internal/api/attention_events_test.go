package api

import (
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
)

func attentionKinds(t *testing.T, m sseMsg) []string {
	t.Helper()
	if m.Event != "attention" {
		t.Fatalf("got %q (%s), want an attention event", m.Event, m.Data)
	}
	var items []struct{ Kind, Hash string }
	mustJSON(t, m.Data, &items)
	out := []string{}
	for _, i := range items {
		out = append(out, i.Kind+":"+i.Hash)
	}
	return out
}

func TestAttentionEventFollowsTheSnapshotAndOnlyFiresOnChange(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.AttentionEvery = 15 * time.Millisecond })
	e.signIn()
	s := e.events()
	if m := s.nextAny(t); m.Event != "snapshot" {
		t.Fatalf("first message is %q", m.Event)
	}
	if got := attentionKinds(t, s.nextAny(t)); len(got) != 0 {
		t.Fatalf("initial attention = %v", got)
	}

	// A change to the list: a torrent with an error.
	bad := torrent("E1", "broken.mkv")
	bad.Message = "Unregistered torrent"
	e.add(bad)
	if m := s.nextAny(t); m.Event != "patch" {
		t.Fatalf("want the patch first, got %q", m.Event)
	}
	if got := attentionKinds(t, s.nextAny(t)); len(got) != 1 || got[0] != "torrent_error:E1" {
		t.Fatalf("attention = %v", got)
	}

	// Patches that leave the list as it was send no attention event, however
	// many polls and ticks go by.
	for i, h := range []string{"H2", "H3"} {
		time.Sleep(80 * time.Millisecond)
		e.add(torrent(h, "fine"+h))
		if m := s.nextAny(t); m.Event != "patch" {
			t.Fatalf("round %d: got %q (%s)", i, m.Event, m.Data)
		}
	}

	// A change that comes with no patch at all (a problem saved by the mover)
	// is found by the periodic check.
	if err := e.db.UpsertProblem(db.Problem{Kind: "move_failed", Hash: "M1", Name: "stuck", Reason: "The folder is full.", Since: 5}); err != nil {
		t.Fatal(err)
	}
	got := attentionKinds(t, s.nextAny(t))
	if strings.Join(got, ",") != "move_failed:M1,torrent_error:E1" {
		t.Errorf("attention = %v", got)
	}

	// And it goes again when the item goes.
	if err := e.db.ResolveProblem("move_failed", "M1"); err != nil {
		t.Fatal(err)
	}
	if got := attentionKinds(t, s.nextAny(t)); len(got) != 1 || got[0] != "torrent_error:E1" {
		t.Errorf("attention = %v", got)
	}
}
