package api

import (
	"strings"
	"testing"
)

func TestStaticFilesAndIndexFallback(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		path, body, cache string
	}{
		{"/", "<html>index</html>", "no-cache"},
		{"/index.html", "<html>index</html>", "no-cache"},
		{"/settings/profile", "<html>index</html>", "no-cache"}, // a client-side route
		{"/assets/app-abc.js", "console.log(1)", "public, max-age=31536000, immutable"},
		{"/assets/app-abc.css", "a{}", "public, max-age=31536000, immutable"},
		{"/favicon.svg", "<svg/>", ""},
	}
	for _, c := range cases {
		r := e.do("GET", c.path, nil)
		if r.status != 200 || !strings.Contains(string(r.body), c.body) {
			t.Errorf("GET %s: %d %q", c.path, r.status, r.body)
		}
		if got := r.header.Get("Cache-Control"); got != c.cache {
			t.Errorf("GET %s: Cache-Control = %q, want %q", c.path, got, c.cache)
		}
	}
}

func TestMissingAssetIsNotTheIndexPage(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/assets/missing.js", nil)
	if r.status != 404 || strings.Contains(string(r.body), "<html>") {
		t.Errorf("missing asset: %d %q", r.status, r.body)
	}
}

func TestStaticAcceptsOnlyReads(t *testing.T) {
	e := newEnv(t)
	if r := e.do("POST", "/settings", `{}`, noCSRF()); r.status == 200 {
		t.Errorf("POST to a page: %d", r.status)
	}
}

func TestTheManifestIsServedAsJSONWithoutSigningIn(t *testing.T) {
	e := newEnv(t, withBase("/agos"))
	r := e.do("GET", "/agos/manifest.webmanifest", nil, anon())
	if r.status != 200 || r.header.Get("Content-Type") != "application/manifest+json" {
		t.Errorf("manifest: %d %q", r.status, r.header.Get("Content-Type"))
	}
	if !strings.Contains(string(r.body), `"start_url":"./"`) {
		t.Errorf("manifest body: %q", r.body)
	}
}
