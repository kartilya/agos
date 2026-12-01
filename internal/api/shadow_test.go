package api

import (
	"fmt"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/shadow"
)

// observe feeds the tracker the way main does, but at once.
func (e *env) observe(tr *shadow.Tracker) {
	e.t.Helper()
	tr.Observe(e.store.Snapshot().Torrents, HoldLabel(e.db))
}

type shadowOut struct {
	Report    shadow.Report
	StillHere []db.RulePick
	Missed    []db.RulePick
}

func TestShadowReportInSavedAndItsLists(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	tr := shadow.New(e.db, e.clock.Now)
	e.add(tvTorrent("a1", "TV", 22), tvTorrent("a2", "TV", 22), tvTorrent("a3", "TV", 1))
	if r := e.do("POST", "/api/saved", oldTV); r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	e.observe(tr)
	e.fake.Remove("a1")
	e.fake.Remove("a3")
	e.add()
	e.clock.Advance(10)
	e.observe(tr)

	r := e.do("GET", "/api/saved", nil)
	var list struct{ Saved []savedBody }
	r.json(t, &list)
	sh := list.Saved[0].Shadow
	if sh == nil || sh.Picked != 2 || sh.Removed != 1 || sh.Missed != 1 || sh.Ready {
		t.Fatalf("shadow = %+v (%s)", sh, r.body)
	}
	r = e.do("GET", "/api/rules/1/shadow", nil)
	var out shadowOut
	r.json(t, &out)
	if r.status != 200 || len(out.Missed) != 1 || out.Missed[0].Name != "a3" || out.Report.Missed != 1 {
		t.Fatalf("lists: %d %s", r.status, r.body)
	}
	e.do("POST", "/api/saved", `{"name":"F","sentence":{"state":"any"},"action":""}`)
	r = e.do("GET", "/api/saved", nil)
	r.json(t, &list)
	if list.Saved[1].Shadow != nil {
		t.Errorf("a filter has a shadow: %s", r.body)
	}
	if r := e.do("GET", "/api/rules/2/shadow", nil); r.status != 404 {
		t.Errorf("filter shadow: %d", r.status)
	}
	e.do("DELETE", "/api/saved/1", nil)
	if ps, _ := e.db.RulePicks(1); len(ps) != 0 {
		t.Errorf("record kept: %+v", ps)
	}
}

func TestEditingARuleRestartsItsWeek(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	tr := shadow.New(e.db, e.clock.Now)
	e.add(tvTorrent("a1", "TV", 22))
	e.do("POST", "/api/saved", oldTV)
	e.observe(tr)
	e.clock.Advance(time.Hour)
	rename := `{"name":"Renamed","sentence":{"label":"TV","state":"finished","age":{"clock":"finished","op":"more","n":3,"unit":"weeks"}},"action":"removeData"}`
	var b savedBody
	r := e.do("PUT", "/api/saved/1", rename)
	r.json(t, &b)
	if b.Shadow == nil || b.Shadow.Picked != 1 || b.Created != clockNow {
		t.Fatalf("a rename restarted the week: %s", r.body)
	}
	edited := `{"name":"Renamed","sentence":{"label":"TV","state":"finished","age":{"clock":"finished","op":"more","n":4,"unit":"weeks"}},"action":"removeData"}`
	r = e.do("PUT", "/api/saved/1", edited)
	r.json(t, &b)
	if b.Shadow == nil || b.Shadow.Picked != 0 || b.Created != e.clock.Now().Unix() {
		t.Fatalf("not restarted: %s", r.body)
	}
}

const oldTVBody = `{"name":"%s","sentence":{"label":"TV","state":"finished","age":{"clock":"finished","op":"more","n":3,"unit":"weeks"}},"action":"%s","enabled":%v}`

func TestShadowWeekAcrossFilterAndRuleChanges(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	tr := shadow.New(e.db, e.clock.Now)
	e.add(tvTorrent("a1", "TV", 22))
	put := func(action string, enabled bool) savedBody {
		var b savedBody
		r := e.do("PUT", "/api/saved/1", fmt.Sprintf(oldTVBody, "R", action, enabled))
		if r.status != 200 {
			t.Fatalf("put: %d %s", r.status, r.body)
		}
		r.json(t, &b)
		return b
	}
	// A filter has no record; made a rule, its week starts then.
	e.do("POST", "/api/saved", fmt.Sprintf(oldTVBody, "R", "", true))
	e.clock.Advance(time.Hour)
	b := put("removeData", true)
	if b.Created != e.clock.Now().Unix() || b.Shadow == nil || b.Shadow.Picked != 0 {
		t.Fatalf("filter to rule: %+v", b)
	}
	e.observe(tr)
	e.clock.Advance(time.Hour)
	b = put("removeData", false) // a toggle keeps the week
	if b.Shadow.Picked != 1 || b.Created != clockNow+3600 {
		t.Fatalf("toggle: %+v", b)
	}
	b = put("", true) // rule to filter drops the record
	if b.Shadow != nil {
		t.Fatalf("filter has a shadow: %+v", b)
	}
	if ps, _ := e.db.RulePicks(1); len(ps) != 0 {
		t.Fatalf("record kept: %+v", ps)
	}
}
