package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/attention"
)

func TestSettingsDefaultsAndRoundTrip(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r := e.do("GET", "/api/settings", nil)
	var got map[string]any
	r.json(t, &got)
	if r.status != 200 || got["attention.excludeLabel"] != "" || got["disk.minFreePercent"] != float64(10) || got["holdLabel"] != "" || len(got) != 3 {
		t.Fatalf("defaults: %d %s", r.status, r.body)
	}
	r = e.do("PUT", "/api/settings", map[string]any{"attention.excludeLabel": "Keep", "disk.minFreePercent": 7.5})
	r.json(t, &got)
	if r.status != 200 || got["attention.excludeLabel"] != "Keep" || got["disk.minFreePercent"] != 7.5 {
		t.Fatalf("put: %d %s", r.status, r.body)
	}
	r = e.do("GET", "/api/settings", nil)
	r.json(t, &got)
	if got["attention.excludeLabel"] != "Keep" || got["disk.minFreePercent"] != 7.5 {
		t.Errorf("not kept: %s", r.body)
	}
	// One key alone leaves the other as it was.
	e.do("PUT", "/api/settings", map[string]any{"disk.minFreePercent": 0})
	r = e.do("GET", "/api/settings", nil)
	r.json(t, &got)
	if got["attention.excludeLabel"] != "Keep" || got["disk.minFreePercent"] != float64(0) {
		t.Errorf("partial put: %s", r.body)
	}
	// An empty label clears the exclusion.
	e.do("PUT", "/api/settings", map[string]any{"attention.excludeLabel": ""})
	r = e.do("GET", "/api/settings", nil)
	r.json(t, &got)
	if got["attention.excludeLabel"] != "" {
		t.Errorf("clear: %s", r.body)
	}
}

func TestSettingsValidation(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for name, body := range map[string]any{
		"unknown key":             map[string]any{"nope": 1},
		"unknown beside a valid":  map[string]any{"disk.minFreePercent": 5, "nope": 1},
		"mover keys are not here": map[string]any{"mover.enabled": true},
		"over 50":                 map[string]any{"disk.minFreePercent": 50.5},
		"negative":                map[string]any{"disk.minFreePercent": -1},
		"a string":                map[string]any{"disk.minFreePercent": "5"},
		"null":                    map[string]any{"disk.minFreePercent": nil},
		"bad label":               map[string]any{"attention.excludeLabel": "a,b"},
		"label not text":          map[string]any{"attention.excludeLabel": 4},
		"valid then bad":          map[string]any{"disk.minFreePercent": 5, "attention.excludeLabel": "x;y"},
		"not an object":           []int{1},
	} {
		r := e.do("PUT", "/api/settings", body)
		if r.status != 400 || r.errText(t) == "" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// Nothing was saved by the refused requests.
	r := e.do("GET", "/api/settings", nil)
	if !strings.Contains(string(r.body), `"disk.minFreePercent":10`) {
		t.Errorf("a refused request changed a setting: %s", r.body)
	}
	for _, ok := range []float64{0, 50, 12.5} {
		if r := e.do("PUT", "/api/settings", map[string]any{"disk.minFreePercent": ok}); r.status != 200 {
			t.Errorf("%v: %d %s", ok, r.status, r.body)
		}
	}
}

func TestSettingsChangeWhatNeedsYou(t *testing.T) {
	var disks stubDisks
	e := newEnv(t, func(d *Deps) { d.Disks = &disks })
	e.signIn()
	disks.list = []attention.Disk{{Path: "/data", Total: 1000, Free: 150, CheckedAt: e.clock.Now().Unix()}}
	bad := torrent("E1", "broken.mkv")
	bad.Message = "Unregistered torrent"
	bad.Custom["1"] = "Keep"
	e.add(bad)
	if h := e.home(); len(h.Attention) != 1 {
		t.Fatalf("error torrent: %+v", h.Attention)
	}
	e.do("PUT", "/api/settings", map[string]any{"attention.excludeLabel": "Keep", "disk.minFreePercent": 20})
	h := e.home()
	if len(h.Attention) != 1 || h.Attention[0].Kind != "disk_low" {
		t.Errorf("attention = %+v", h.Attention)
	}
	e.do("PUT", "/api/settings", map[string]any{"disk.minFreePercent": 0})
	if h := e.home(); len(h.Attention) != 0 {
		t.Errorf("warning off: %+v", h.Attention)
	}
}

// secondSession signs the same user in again and returns that cookie.
func (e *env) secondSession() string {
	e.t.Helper()
	r := e.do("POST", "/api/login", map[string]string{"name": testName, "password": testPass}, anon())
	if r.status != 200 {
		e.t.Fatalf("login: %d %s", r.status, r.body)
	}
	return sessionCookie(e.t, r).Value
}

func TestPasswordChange(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	other := e.secondSession()
	newPass := "a different long phrase"

	r := e.do("POST", "/api/password", map[string]string{"current": testPass, "new": newPass})
	if r.status != 204 {
		t.Fatalf("change: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/api/actions", map[string]any{"kind": "undo"}); r.status == 401 {
		t.Error("the caller's session ended")
	}
	if me := e.do("GET", "/api/me", nil, withCookie(&http.Cookie{Name: "agos_session", Value: other})); !strings.Contains(string(me.body), `"user":null`) {
		t.Errorf("the other session survived: %s", me.body)
	}
	if r := e.do("POST", "/api/login", map[string]string{"name": testName, "password": testPass}, anon()); r.status != 401 {
		t.Errorf("old password still works: %d", r.status)
	}
	if r := e.do("POST", "/api/login", map[string]string{"name": testName, "password": newPass}, anon()); r.status != 200 {
		t.Errorf("new password does not work: %d", r.status)
	}
}

func TestPasswordChangeRefusals(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	other := e.secondSession()
	for name, c := range map[string]struct {
		body   any
		status int
	}{
		"wrong current": {map[string]string{"current": "not the one at all", "new": "a different long phrase"}, 403},
		"too short":     {map[string]string{"current": testPass, "new": "short"}, 400},
		"too long":      {map[string]string{"current": testPass, "new": strings.Repeat("x", 73)}, 400},
		"no current":    {map[string]string{"new": "a different long phrase"}, 403},
		"no new":        {map[string]string{"current": testPass}, 400},
		"extra field":   {map[string]string{"current": testPass, "new": "a different long phrase", "x": "y"}, 400},
	} {
		if r := e.do("POST", "/api/password", c.body); r.status != c.status {
			t.Errorf("%s: %d %s, want %d", name, r.status, r.body, c.status)
		}
	}
	// Nothing changed: the password and the other session are as they were.
	if me := e.do("GET", "/api/me", nil, withCookie(&http.Cookie{Name: "agos_session", Value: other})); strings.Contains(string(me.body), `"user":null`) {
		t.Error("a refused change ended the other session")
	}
	if r := e.do("POST", "/api/login", map[string]string{"name": testName, "password": testPass}, anon()); r.status != 200 {
		t.Errorf("old password broke: %d", r.status)
	}
}

func TestPasswordChangeSharesTheLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for i := 0; i < loginFailures; i++ {
		if r := e.do("POST", "/api/password", map[string]string{"current": "wrong password here", "new": "a different long phrase"}); r.status != 403 {
			t.Fatalf("attempt %d: %d", i, r.status)
		}
	}
	r := e.do("POST", "/api/password", map[string]string{"current": testPass, "new": "a different long phrase"})
	if r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Errorf("after %d wrong tries: %d %s", loginFailures, r.status, r.body)
	}
	// The same budget as sign-in: that is locked too.
	if r := e.do("POST", "/api/login", map[string]string{"name": testName, "password": testPass}, anon()); r.status != 429 {
		t.Errorf("login: %d", r.status)
	}
	e.clock.Advance(loginWindow + time.Second)
	if r := e.do("POST", "/api/password", map[string]string{"current": testPass, "new": "a different long phrase"}); r.status != 204 {
		t.Errorf("after the window: %d %s", r.status, r.body)
	}
}

func TestPasswordChangeOfAnInvalidNewPasswordIsNotAFailedAttempt(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for i := 0; i < loginFailures+2; i++ {
		if r := e.do("POST", "/api/password", map[string]string{"current": testPass, "new": "short"}); r.status != 400 {
			t.Fatalf("attempt %d: %d", i, r.status)
		}
	}
}

// Settings shows where rtorrent is reached, read-only: it is in the body when
// the program knows it, and a PUT cannot change it.
func TestSettingsShowRtorrentAddressReadOnly(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.ClientAddress = "unix:/run/rtorrent.sock" })
	e.signIn()
	var got map[string]any
	r := e.do("GET", "/api/settings", nil)
	r.json(t, &got)
	if r.status != 200 || got["rtorrent"] != "unix:/run/rtorrent.sock" {
		t.Fatalf("get: %d %s", r.status, r.body)
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"rtorrent": "tcp:evil:1"}); r.status != 400 {
		t.Errorf("a PUT of the address should be refused, got %d %s", r.status, r.body)
	}
	r = e.do("GET", "/api/settings", nil)
	r.json(t, &got)
	if got["rtorrent"] != "unix:/run/rtorrent.sock" {
		t.Errorf("address changed: %s", r.body)
	}
}

// The address is shown as configured: cmd/agos accepts only unix:<path> or
// tcp:<host:port>, so it can't carry credentials, and a path may hold an "@".
func TestSettingsRtorrentAddressShownAsConfigured(t *testing.T) {
	for _, in := range []string{"tcp:127.0.0.1:5000", "unix:/run/rt@x/rpc.sock", "unix:/run/rtorrent@alice/rpc.sock"} {
		e := newEnv(t, func(d *Deps) { d.ClientAddress = in })
		e.signIn()
		var got map[string]any
		r := e.do("GET", "/api/settings", nil)
		r.json(t, &got)
		if got["rtorrent"] != in {
			t.Errorf("%q shown as %s", in, r.body)
		}
	}
}
