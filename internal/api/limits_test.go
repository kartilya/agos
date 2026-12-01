package api

import "testing"

type limitsOut struct {
	Down, Up int64
	Kept     *struct{ Down, Up int64 }
}

func TestSpeedLimitsStartUnlimitedAndUnset(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	var out limitsOut
	r := e.do("GET", "/api/limits", nil)
	r.json(t, &out)
	if r.status != 200 || out.Down != 0 || out.Up != 0 || out.Kept != nil {
		t.Fatalf("%d %s", r.status, r.body)
	}
}

func TestSettingSpeedLimits(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	var out limitsOut
	r := e.do("PUT", "/api/limits", map[string]any{"down": 5000, "up": 0})
	r.json(t, &out)
	if r.status != 200 || out.Down != 5000 || out.Up != 0 || out.Kept == nil || out.Kept.Down != 5000 || out.Kept.Up != 0 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if down, up := e.fake.Limits(); down != 5000*1024 || up != 0 {
		t.Errorf("rtorrent has %d and %d bytes a second", down, up)
	}
}

func TestLimitsRtorrentForgotAreStillRemembered(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.do("PUT", "/api/limits", map[string]any{"down": 800, "up": 200})
	e.fake.ForgetLimits()
	var out limitsOut
	r := e.do("GET", "/api/limits", nil)
	r.json(t, &out)
	if out.Down != 0 || out.Up != 0 || out.Kept == nil || out.Kept.Down != 800 || out.Kept.Up != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
}

func TestABadSpeedLimitChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.do("PUT", "/api/limits", map[string]any{"down": 100, "up": 100})
	for name, body := range map[string]map[string]any{
		"one missing": {"down": 5},
		"negative":    {"down": -1, "up": 0},
		"too big":     {"down": 0, "up": 1_000_001},
		"a fraction":  {"down": 1.5, "up": 0},
		"text":        {"down": "fast", "up": 0},
	} {
		if r := e.do("PUT", "/api/limits", body); r.status != 400 || r.errText(t) == "" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if r := e.do("PUT", "/api/limits", map[string]any{"down": 1, "up": 1}, anon()); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
	if down, up := e.fake.Limits(); down != 100*1024 || up != 100*1024 {
		t.Errorf("a refused request changed the limits: %d %d", down, up)
	}
}

func TestSpeedLimitsTimeOutWithA503(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.fake.Stall(3_000_000_000)
	if r := e.do("GET", "/api/limits", nil); r.status != 503 {
		t.Errorf("get: %d %s", r.status, r.body)
	}
	if r := e.do("PUT", "/api/limits", map[string]any{"down": 1, "up": 1}); r.status != 503 {
		t.Errorf("put: %d %s", r.status, r.body)
	}
}

func TestSettingLimitsRecordsWhichRtorrentHasThem(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.do("PUT", "/api/limits", map[string]any{"down": 800, "up": 200})
	pid, ok, err := e.db.Get("limit.pid")
	if err != nil || !ok || pid == "" || pid == "0" {
		t.Fatalf("limit.pid = %q, %v, %v", pid, ok, err)
	}
}
