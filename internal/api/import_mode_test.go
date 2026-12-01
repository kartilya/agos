package api

import (
	"encoding/json"
	"testing"

	"getagos.app/agos/internal/follow"
)

// Follows an older import made with "contains" get the "starts" an anchored
// pattern converts to now, when that is all that differs and they are still
// paused. Anything the owner touched is left alone.
func TestReimportCorrectsTheModeOfUntouchedImports(t *testing.T) {
	e, _, _ := secretEnv(t)
	dir := sampleRutorrent(t)
	e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	rows, _ := e.db.ListShows()
	byName := map[string]int64{}
	for _, row := range rows {
		var sp follow.Show
		json.Unmarshal([]byte(row.Spec), &sp)
		if sp.Match.Mode != "starts" {
			t.Fatalf("%s imported with mode %q", row.Name, sp.Match.Mode)
		}
		sp.Match.Mode = "contains" // as the first import wrote it
		switch row.Name {
		case "Severance (2)":
			row.Enabled = true // turned on by the owner
		case "No Feed":
			sp.Label = "kept" // edited by the owner
		}
		raw, _ := json.Marshal(sp)
		row.Spec = string(raw)
		e.db.UpdateShow(row)
		byName[row.Name] = row.ID
	}

	var rd struct {
		Shows []struct {
			Name       string
			Known      bool
			WillUpdate bool `json:"willUpdate"`
		}
	}
	e.do("POST", "/api/import/rutorrent/read", map[string]any{"path": dir}).json(t, &rd)
	will := map[string]bool{}
	for _, s := range rd.Shows {
		will[s.Name] = s.WillUpdate
	}
	want := map[string]bool{"Severance": true, "Severance (2)": false, "Matlock (2024)": true, "No Feed": false, "Lost Feed": true}
	for n, w := range want {
		if will[n] != w {
			t.Errorf("%s: willUpdate %v, want %v", n, will[n], w)
		}
	}

	var got map[string]int
	r := e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	r.json(t, &got)
	if r.status != 200 || got["updated"] != 3 || got["shows"] != 0 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	for n, w := range want {
		row, _, _ := e.db.GetShow(byName[n])
		var sp follow.Show
		json.Unmarshal([]byte(row.Spec), &sp)
		if wantMode := map[bool]string{true: "starts", false: "contains"}[w]; sp.Match.Mode != wantMode {
			t.Errorf("%s: mode %q, want %q", n, sp.Match.Mode, wantMode)
		}
		if n == "No Feed" && sp.Label != "kept" {
			t.Errorf("the owner's label was lost")
		}
	}
	e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir}).json(t, &got)
	if got["updated"] != 0 {
		t.Errorf("a second import updated %d", got["updated"])
	}
}

// An owner who picked "is" (or anything but "contains") on a paused imported
// follow keeps it: a re-import corrects only the "contains" an older import
// wrote.
func TestReimportKeepsTheOwnersModeChoice(t *testing.T) {
	e, _, _ := secretEnv(t)
	dir := sampleRutorrent(t)
	e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir})
	rows, _ := e.db.ListShows()
	var id int64
	for _, row := range rows {
		if row.Name != "Severance" {
			continue
		}
		var sp follow.Show
		json.Unmarshal([]byte(row.Spec), &sp)
		sp.Match.Mode = "is"
		raw, _ := json.Marshal(sp)
		row.Spec = string(raw)
		if _, err := e.db.UpdateShow(row); err != nil {
			t.Fatal(err)
		}
		id = row.ID
	}
	var rd struct {
		Shows []struct {
			Name       string
			WillUpdate bool `json:"willUpdate"`
		}
	}
	e.do("POST", "/api/import/rutorrent/read", map[string]any{"path": dir}).json(t, &rd)
	for _, s := range rd.Shows {
		if s.WillUpdate {
			t.Errorf("%s: willUpdate", s.Name)
		}
	}
	var got map[string]int
	e.do("POST", "/api/import/rutorrent", map[string]any{"path": dir}).json(t, &got)
	row, _, _ := e.db.GetShow(id)
	var sp follow.Show
	json.Unmarshal([]byte(row.Spec), &sp)
	if got["updated"] != 0 || sp.Match.Mode != "is" {
		t.Errorf("updated %d, mode %q: the owner's \"is\" was overwritten", got["updated"], sp.Match.Mode)
	}
}
