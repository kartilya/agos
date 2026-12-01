package db

import "testing"

func TestRulePickLifecycle(t *testing.T) {
	d := openTemp(t)
	get := func(hash string) (RulePick, bool) {
		ps, err := d.RulePicks(1)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if p.Hash == hash {
				return p, true
			}
		}
		return RulePick{}, false
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(d.NotePicked(1, "a", "A", 5, 100))
	must(d.NotePicked(1, "a", "A", 5, 200))
	if p, _ := get("a"); p.Picked != 100 || p.Gone != 0 || p.Name != "A" || p.Size != 5 {
		t.Fatalf("picked twice: %+v", p)
	}
	must(d.NoteGone(1, "a", "A", 5, 300))
	if p, _ := get("a"); p.Picked != 100 || p.Gone != 300 {
		t.Fatalf("gone: %+v", p)
	}
	must(d.NoteGone(1, "m", "M", 7, 310))
	if p, ok := get("m"); !ok || p.Picked != 0 || p.Gone != 310 || p.Name != "M" {
		t.Fatalf("miss: %+v %v", p, ok)
	}
	must(d.NoteBack(1, "a"))
	must(d.NoteBack(1, "m"))
	if p, _ := get("a"); p.Picked != 100 || p.Gone != 0 {
		t.Fatalf("back: %+v", p)
	}
	if _, ok := get("m"); ok {
		t.Fatal("a miss that came back was kept")
	}
	must(d.NotePicked(2, "x", "X", 1, 1))
	must(d.DeleteRulePicks(1))
	if ps, _ := d.RulePicks(1); len(ps) != 0 {
		t.Fatalf("not emptied: %+v", ps)
	}
	if ps, _ := d.RulePicks(2); len(ps) != 1 {
		t.Fatal("another rule's record was deleted")
	}
	must(d.RestartSaved(99, 5)) // unknown id is not an error
}
