package api

import (
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

func withFiles(e *env) {
	x := torrent("H1", "Show.S01")
	x.FileList = []fake.File{{Path: "a.mkv", Size: 10, Priority: 1}, {Path: "b.mkv", Size: 10, Priority: 1}, {Path: "c.nfo", Size: 1, Priority: 1}}
	e.add(x)
}

func priorities(e *env) []int {
	x, _ := e.fake.Torrent("H1")
	var out []int
	for _, f := range x.FileList {
		out = append(out, f.Priority)
	}
	return out
}

func same(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSettingSomeFilesPriorities(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withFiles(e)
	var list []map[string]any
	r := e.do("PUT", "/api/torrents/H1/files/priority", map[string]any{"indexes": []int{0, 2}, "priority": 0})
	r.json(t, &list)
	if r.status != 200 || len(list) != 3 || list[0]["priority"] != float64(0) || list[1]["priority"] != float64(1) || list[2]["priority"] != float64(0) {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if got := priorities(e); !same(got, []int{0, 1, 0}) {
		t.Errorf("rtorrent has %v", got)
	}
	// A changed number does nothing until rtorrent is told to act on it.
	if x, _ := e.fake.Torrent("H1"); x.PriorityUpdates != 1 {
		t.Errorf("d.update_priorities ran %d times, want 1", x.PriorityUpdates)
	}
}

func TestSettingEveryFilesPriorityIsOneCall(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withFiles(e)
	before := len(e.fake.Calls())
	r := e.do("PUT", "/api/torrents/H1/files/priority", map[string]any{"all": true, "priority": 2})
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if got := priorities(e); !same(got, []int{2, 2, 2}) {
		t.Errorf("rtorrent has %v", got)
	}
	for _, m := range e.fake.Calls()[before:] {
		if m == "f.priority.set" {
			t.Error("every file was set one call at a time")
		}
	}
}

func TestABadPriorityRequestChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	withFiles(e)
	many := make([]int, maxPriorityFiles+1)
	for _, c := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"no priority", map[string]any{"indexes": []int{0}}, 400},
		{"priority 3", map[string]any{"indexes": []int{0}, "priority": 3}, 400},
		{"priority -1", map[string]any{"all": true, "priority": -1}, 400},
		{"no files", map[string]any{"priority": 0}, 400},
		{"files and all", map[string]any{"indexes": []int{0}, "all": true, "priority": 0}, 400},
		{"too many", map[string]any{"indexes": many, "priority": 0}, 400},
		{"past the end", map[string]any{"indexes": []int{0, 3}, "priority": 0}, 409},
		{"negative", map[string]any{"indexes": []int{-1}, "priority": 0}, 409},
	} {
		r := e.do("PUT", "/api/torrents/H1/files/priority", c.body)
		if r.status != c.want || r.errText(t) == "" {
			t.Errorf("%s: %d %s, want %d", c.name, r.status, r.body, c.want)
		}
	}
	if r := e.do("PUT", "/api/torrents/GHOST/files/priority", map[string]any{"all": true, "priority": 0}); r.status != 404 {
		t.Errorf("unknown torrent: %d", r.status)
	}
	if r := e.do("PUT", "/api/torrents/H1/files/priority", map[string]any{"all": true, "priority": 0}, anon()); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
	if got := priorities(e); !same(got, []int{1, 1, 1}) {
		t.Errorf("a refused request changed priorities: %v", got)
	}
}
