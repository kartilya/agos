package api

import (
	"strings"
	"testing"
)

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, p := range []string{"/", "/assets/app-abc.js", "/some/route", "/api/me", "/api/nothing", "/healthz"} {
		r := e.do("GET", p, nil)
		for k, want := range map[string]string{
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "same-origin",
			"X-Frame-Options":         "DENY",
			"Content-Security-Policy": "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'",
		} {
			if got := r.header.Get(k); got != want {
				t.Errorf("GET %s: %s = %q, want %q", p, k, got, want)
			}
		}
	}
	if r := e.do("POST", "/api/login", `{}`, noCSRF()); r.header.Get("X-Frame-Options") != "DENY" {
		t.Error("an error response lacks the security headers")
	}
}

func TestAPIResponsesAreNotCached(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/me"}, {"GET", "/api/nothing"}, {"POST", "/api/actions"}, {"POST", "/api/login"},
		{"GET", "/api/torrents/NOPE/files"},
	} {
		if got := e.do(c.method, c.path, `{}`, anon()).header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s %s: Cache-Control = %q", c.method, c.path, got)
		}
	}
}

func TestUnknownAPIPathIsAJSONNotFound(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/api", "/api/", "/api/nothing", "/api/torrents/x/unknown"} {
		r := e.do("GET", p, nil)
		if r.status != 404 || !strings.HasPrefix(r.header.Get("Content-Type"), "application/json") || r.errText(t) == "" {
			t.Errorf("GET %s: %d %q %s", p, r.status, r.header.Get("Content-Type"), r.body)
		}
	}
	// A known path with the wrong method is also JSON, never the index page.
	if r := e.do("GET", "/api/actions", nil); strings.Contains(string(r.body), "<html>") || r.errText(t) == "" {
		t.Errorf("GET /api/actions: %d %s", r.status, r.body)
	}
}

func TestRequestBodiesAreCappedAndStrict(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	big := `{"name":"tala","password":"` + strings.Repeat("a", 1<<20) + `"}`
	if r := e.do("POST", "/api/login", big, anon()); r.status != 413 || r.errText(t) == "" {
		t.Errorf("1 MiB body: %d %s", r.status, r.body)
	}
	for _, body := range []string{
		`{"name":"tala","password":"x","extra":1}`, // unknown field
		`{"name":"tala","password":"x"} {"a":1}`,   // trailing data
		`not json`, ``, `[]`,
	} {
		if r := e.do("POST", "/api/login", body, anon()); r.status != 400 || r.errText(t) == "" {
			t.Errorf("body %q: %d %s", body, r.status, r.body)
		}
	}
}

func TestErrorsAreAPlainSentenceInJSON(t *testing.T) {
	e := newEnv(t)
	r := e.do("POST", "/api/actions", map[string]any{}, anon())
	if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	var m map[string]any
	r.json(t, &m)
	if len(m) != 1 || m["error"] == "" {
		t.Errorf("error body = %s", r.body)
	}
}

func TestHealthz(t *testing.T) {
	e := newEnv(t)
	if r := e.do("GET", "/healthz", nil); r.status != 200 || string(r.body) != "ok" {
		t.Errorf("healthz: %d %s", r.status, r.body)
	}
}
