package db

import "testing"

func TestSavedRoundTrip(t *testing.T) {
	d := openTemp(t)
	if l, err := d.ListSaved(); err != nil || l == nil || len(l) != 0 {
		t.Fatalf("empty list = %v, %v", l, err)
	}
	a, err := d.CreateSaved(Saved{Name: "TV", Sentence: `{"a":1}`, Action: "removeData", Enabled: true, Created: 10})
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.CreateSaved(Saved{Name: "Big", Sentence: `{"b":2}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if a != 1 || b != 2 {
		t.Fatalf("ids = %d, %d", a, b)
	}
	l, err := d.ListSaved()
	if err != nil || len(l) != 2 || l[0].ID != 1 || l[1].ID != 2 {
		t.Fatalf("list = %+v, %v", l, err)
	}
	if l[1].Created == 0 {
		t.Error("zero Created was not set to now")
	}
	s, ok, err := d.GetSaved(1)
	if err != nil || !ok || s.Name != "TV" || s.Sentence != `{"a":1}` || s.Action != "removeData" || !s.Enabled || s.Created != 10 {
		t.Fatalf("get = %+v, %v, %v", s, ok, err)
	}
	if _, ok, err := d.GetSaved(99); ok || err != nil {
		t.Fatalf("get 99: ok=%v err=%v", ok, err)
	}
}

func TestSavedUpdateClearsSnooze(t *testing.T) {
	d := openTemp(t)
	d.CreateSaved(Saved{Name: "TV", Sentence: `{}`, Action: "stop", Enabled: true})
	if err := d.SnoozeSaved(1, "abc"); err != nil {
		t.Fatal(err)
	}
	if s, _, _ := d.GetSaved(1); s.Snoozed != "abc" {
		t.Fatalf("snoozed = %q", s.Snoozed)
	}
	ok, err := d.UpdateSaved(Saved{ID: 1, Name: "TV2", Sentence: `{"x":1}`, Action: "remove", Enabled: false})
	if err != nil || !ok {
		t.Fatalf("update = %v, %v", ok, err)
	}
	s, _, _ := d.GetSaved(1)
	if s.Snoozed != "" || s.Name != "TV2" || s.Sentence != `{"x":1}` || s.Action != "remove" || s.Enabled {
		t.Fatalf("after update = %+v", s)
	}
	if ok, err := d.UpdateSaved(Saved{ID: 99, Name: "x", Sentence: `{}`}); ok || err != nil {
		t.Fatalf("update 99 = %v, %v", ok, err)
	}
}

func TestSavedDelete(t *testing.T) {
	d := openTemp(t)
	d.CreateSaved(Saved{Name: "a", Sentence: `{}`, Enabled: true})
	d.CreateSaved(Saved{Name: "b", Sentence: `{}`, Enabled: true})
	if err := d.DeleteSaved(1); err != nil {
		t.Fatal(err)
	}
	if l, _ := d.ListSaved(); len(l) != 1 || l[0].ID != 2 {
		t.Fatalf("list = %+v", l)
	}
	if err := d.DeleteSaved(1); err != nil {
		t.Fatalf("second delete: %v", err)
	}
}
