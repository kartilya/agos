package api

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

const clockNow = 1_700_000_000

func tvTorrent(hash, label string, finishedAgoDays int64) fake.T {
	x := torrent(hash, hash)
	x.Custom["1"] = label
	x.Finished = clockNow - finishedAgoDays*86400
	return x
}

const oldTV = `{"name":"Old TV","sentence":{"label":"TV","state":"finished","age":{"clock":"finished","op":"more","n":3,"unit":"weeks"}},"action":"removeData"}`

func TestHoldLabelSetting(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r := e.do("PUT", "/api/settings", map[string]any{"holdLabel": "Keep"})
	var got map[string]any
	r.json(t, &got)
	if r.status != 200 || got["holdLabel"] != "Keep" {
		t.Fatalf("put: %d %s", r.status, r.body)
	}
	r = e.do("GET", "/api/settings", nil)
	r.json(t, &got)
	if got["holdLabel"] != "Keep" {
		t.Errorf("not kept: %s", r.body)
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"holdLabel": "a/b\n"}); r.status != 400 || r.errText(t) != "That isn't a usable label." {
		t.Errorf("bad label: %d %s", r.status, r.body)
	}
	rule := `{"name":"Keepers","sentence":{"label":"keep","state":"any"},"action":"stop"}`
	r = e.do("POST", "/api/saved", rule)
	if r.status != 400 || r.errText(t) != `Torrents labelled "keep" are held. No rule can touch them.` {
		t.Errorf("rule on held label: %d %s", r.status, r.body)
	}
	filter := `{"name":"Keepers","sentence":{"label":"Keep","state":"any"},"action":""}`
	if r := e.do("POST", "/api/saved", filter); r.status != 201 {
		t.Errorf("filter on held label: %d %s", r.status, r.body)
	}
	// Turning it off lets the rule through.
	e.do("PUT", "/api/settings", map[string]any{"holdLabel": ""})
	if r := e.do("POST", "/api/saved", strings.Replace(rule, "Keepers", "Keepers2", 1)); r.status != 201 {
		t.Errorf("rule with hold off: %d %s", r.status, r.body)
	}
}

func TestSavedCRUD(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("a1", "TV", 22), tvTorrent("a2", "TV", 22), tvTorrent("a3", "TV", 1), tvTorrent("a4", "Movies", 30))
	r := e.do("POST", "/api/saved", oldTV)
	var b savedBody
	r.json(t, &b)
	if r.status != 201 || b.Text != "TV torrents that finished more than 3 weeks ago" || !b.Enabled || b.Count != 2 || b.Size != 200 || b.ID == 0 {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	var list struct{ Saved []savedBody }
	r = e.do("GET", "/api/saved", nil)
	r.json(t, &list)
	if len(list.Saved) != 1 || list.Saved[0].Name != "Old TV" {
		t.Fatalf("list: %s", r.body)
	}
	path := "/api/saved/" + formatInt(b.ID)
	upd := `{"name":"Older TV","sentence":{"label":"TV","state":"any"},"action":"stop","enabled":false}`
	r = e.do("PUT", path, upd)
	r.json(t, &b)
	if r.status != 200 || b.Name != "Older TV" || b.Enabled || b.Count != 3 {
		t.Fatalf("put: %d %s", r.status, r.body)
	}
	if r := e.do("PUT", "/api/saved/999", upd); r.status != 404 || r.errText(t) != "That saved filter no longer exists." {
		t.Errorf("unknown id: %d %s", r.status, r.body)
	}
	if r := e.do("DELETE", path, nil); r.status != 204 {
		t.Errorf("delete: %d", r.status)
	}
	r = e.do("GET", "/api/saved", nil)
	if strings.TrimSpace(string(r.body)) != `{"saved":[]}` {
		t.Errorf("after delete: %s", r.body)
	}
}

func formatInt(n int64) string { return strconv.FormatInt(n, 10) }

func jsonStr(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func TestSavedValidation(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	mk := func(name, action string) string {
		return `{"name":` + jsonStr(name) + `,"sentence":{"state":"any"},"action":"` + action + `"}`
	}
	cases := []struct {
		name   string
		body   string
		status int
		err    string
	}{
		{"empty name", mk("   ", ""), 400, "Give it a name."},
		{"long name", mk(strings.Repeat("x", 61), ""), 400, "Keep the name under 60 characters."},
		{"bad sentence", `{"name":"x","sentence":{"state":"weird"},"action":""}`, 400, "Pick a state for the torrents."},
		{"bad action", mk("x", "burn"), 400, `There is no action called "burn".`},
	}
	for _, c := range cases {
		r := e.do("POST", "/api/saved", c.body)
		if r.status != c.status || r.errText(t) != c.err {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
	}
	if r := e.do("POST", "/api/saved", mk("Dup", "")); r.status != 201 {
		t.Fatalf("first: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/api/saved", mk("dup", "")); r.status != 409 || r.errText(t) != `There is already one called "dup".` {
		t.Errorf("duplicate: %d %s", r.status, r.body)
	}
	for i := 1; i < 50; i++ {
		if r := e.do("POST", "/api/saved", mk("n"+formatInt(int64(i)), "")); r.status != 201 {
			t.Fatalf("fill %d: %d %s", i, r.status, r.body)
		}
	}
	if r := e.do("POST", "/api/saved", mk("one more", "")); r.status != 400 || r.errText(t) != "50 saved filters is the limit. Delete one first." {
		t.Errorf("limit: %d %s", r.status, r.body)
	}
	var list struct{ Saved []savedBody }
	e.do("GET", "/api/saved", nil).json(t, &list)
	if len(list.Saved) != 50 {
		t.Errorf("refusals stored something: %d rows", len(list.Saved))
	}
	if r := e.do("PUT", "/api/saved/abc", mk("x", "")); r.status != 404 {
		t.Errorf("non-numeric id: %d", r.status)
	}
	if r := e.do("DELETE", "/api/saved/abc", nil); r.status != 404 {
		t.Errorf("non-numeric delete: %d", r.status)
	}
}

func TestSavedNeedsSignInAndHeader(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, c := range [][2]string{{"GET", "/api/saved"}, {"POST", "/api/saved"}, {"POST", "/api/saved/parse"}, {"PUT", "/api/saved/1"}, {"DELETE", "/api/saved/1"}} {
		if r := e.do(c[0], c[1], oldTV, anon()); r.status != 401 {
			t.Errorf("%s %s anon: %d", c[0], c[1], r.status)
		}
	}
	if r := e.do("POST", "/api/saved", oldTV, noCSRF()); r.status != 403 {
		t.Errorf("no header: %d", r.status)
	}
}

func TestParseEndpoint(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("a1", "TV", 22), tvTorrent("a2", "TV", 1))
	r := e.do("POST", "/api/saved/parse", map[string]string{"text": "TV -> Completed, > 3 weeks, remove + delete data"})
	var got struct {
		Sentence struct {
			Label *string
			State string
		}
		Action string
		Text   string
		Count  int
		Size   int64
	}
	r.json(t, &got)
	if r.status != 200 || got.Action != "removeData" || got.Sentence.Label == nil || *got.Sentence.Label != "TV" || got.Sentence.State != "finished" || got.Count != 1 || got.Size != 100 {
		t.Fatalf("parse: %d %s", r.status, r.body)
	}
	r = e.do("POST", "/api/saved/parse", map[string]string{"text": "TV, bigger than 5 GB"})
	var m map[string]any
	r.json(t, &m)
	if r.status != 422 || m["error"] != `Can't work out "bigger than 5 GB".` || m["words"] != "bigger than 5 GB" {
		t.Fatalf("unreadable: %d %s", r.status, r.body)
	}
	if _, has := m["sentence"]; has {
		t.Error("an unreadable text must fill nothing")
	}
	r = e.do("POST", "/api/saved/parse", map[string]string{"text": "labelled Anime"})
	r.json(t, &m)
	if r.status != 422 || m["error"] != `There's no label "Anime".` {
		t.Errorf("unknown label: %d %s", r.status, r.body)
	}
}

func TestARuleNeedsACondition(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("K1", "TV", 22))
	const msg = "A rule needs at least one condition, or it would act on every torrent."
	for _, action := range []string{"stop", "remove", "removeData"} {
		body := `{"name":"Everything","sentence":{"state":"any"},"action":"` + action + `"}`
		if r := e.do("POST", "/api/saved", body); r.status != 422 || r.errText(t) != msg {
			t.Errorf("%s with no condition: %d %s", action, r.status, r.body)
		}
	}
	// A filter that shows everything is harmless.
	filter := e.newRule(`{"name":"Everything","sentence":{"state":"any"},"action":""}`)
	// Giving that filter an action is refused too, and changes nothing.
	r := e.do("PUT", "/api/saved/"+formatInt(filter), `{"name":"Everything","sentence":{"state":"any"},"action":"removeData"}`)
	if r.status != 422 || r.errText(t) != msg {
		t.Errorf("update to a rule with no condition: %d %s", r.status, r.body)
	}
	if row, _, _ := e.db.GetSaved(filter); row.Action != "" {
		t.Errorf("the refused update stored action %q", row.Action)
	}
	if len(e.ruleCards()) != 0 {
		t.Error("a card for a rule with no condition")
	}
	// Any one condition is enough.
	e.newRule(`{"name":"Named","sentence":{"state":"any","name":"K1"},"action":"stop"}`)
}
