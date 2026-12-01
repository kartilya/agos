package api

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func TestNormalizeBase(t *testing.T) {
	ok := map[string]string{
		"":              "",
		"/":             "",
		"/agos":         "/agos",
		"/agos/":        "/agos",
		"agos":          "/agos",
		"agos/":         "/agos",
		"/apps/agos":    "/apps/agos",
		"apps/agos/":    "/apps/agos",
		"/a.b_c~d-1/E2": "/a.b_c~d-1/E2",
	}
	for in, want := range ok {
		got, err := NormalizeBase(in)
		if err != nil || got != want {
			t.Errorf("NormalizeBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"/..", "/a/../b", "../agos", "/a..b", "/.", "/a/./b",
		"http://host/agos", "//host/agos", "/a//b", "host:8080/agos",
		"/agos?x=1", "/agos#top", "/ag os", "/agos\t", "/ag\nos", "/ag\x00os", "/ag\x7fos",
		"/agos%2Fx", "/ägos", "/ag\\os", "/ag'os", `/ag"os`, "/ag<os", "/a@b", "/a;b", "/a,b",
	}
	for _, in := range bad {
		if got, err := NormalizeBase(in); err == nil {
			t.Errorf("NormalizeBase(%q) = %q; want an error", in, got)
		} else if err.Error() == "" {
			t.Errorf("NormalizeBase(%q): empty error", in)
		}
	}
}

var baseStatic = fstest.MapFS{
	"index.html":           {Data: []byte(`<!doctype html><html><head><meta charset="UTF-8" /><link rel="icon" href="./favicon.svg" /><script src="./theme.js"></script><script type="module" crossorigin src="./assets/app-abc.js"></script><link rel="stylesheet" href="./assets/app-abc.css"></head><body><a href="#main">skip</a></body></html>`)},
	"favicon.svg":          {Data: []byte("<svg/>")},
	"theme.js":             {Data: []byte("1")},
	"manifest.webmanifest": {Data: []byte(`{"id":"./","start_url":"./"}`)},
	"assets/app-abc.js":    {Data: []byte("console.log(1)")},
	"assets/app-abc.css":   {Data: []byte("a{}")},
}

func withBase(b string) func(*Deps) {
	return func(d *Deps) { d.Base = b; d.Static = baseStatic }
}

func TestBaseServesEveryRouteUnderItAndNothingOutside(t *testing.T) {
	e := newEnv(t, withBase("/agos"))
	for _, p := range []string{"/agos/", "/agos/api/me", "/agos/assets/app-abc.js", "/agos/favicon.svg", "/agos/torrents/0123456789abcdef", "/agos/settings", "/agos/healthz"} {
		if r := e.do("GET", p, nil, anon()); r.status != 200 {
			t.Errorf("GET %s = %d, want 200", p, r.status)
		}
	}
	for _, p := range []string{"/", "/api/me", "/assets/app-abc.js", "/favicon.svg", "/torrents/abc", "/healthz", "/agosx", "/agosx/api/me", "/other/agos/", "/AGOS/"} {
		if r := e.do("GET", p, nil, anon()); r.status != 404 {
			t.Errorf("GET %s = %d, want 404 outside the base", p, r.status)
		}
	}
	if r := e.do("GET", "/agos", nil, anon()); r.status != 308 || r.header.Get("Location") != "/agos/" {
		t.Errorf("GET /agos = %d %q, want a redirect to /agos/", r.status, r.header.Get("Location"))
	}
	if r := e.do("GET", "/agos?filter=x", nil, anon()); r.header.Get("Location") != "/agos/?filter=x" {
		t.Errorf("redirect drops the query: %q", r.header.Get("Location"))
	}
	// A deep link answers with the index page, like the root does.
	if r := e.do("GET", "/agos/torrents/abc", nil, anon()); !strings.Contains(string(r.body), `id="x"`) && !strings.Contains(string(r.body), "<!doctype html>") {
		t.Errorf("deep link: %q", r.body)
	}
	// A missing asset is still a 404, not the index page.
	if r := e.do("GET", "/agos/assets/missing.js", nil, anon()); r.status != 404 {
		t.Errorf("missing asset under base = %d", r.status)
	}
	// /agos/api/<nothing> is the JSON not-found.
	if r := e.do("GET", "/agos/api/nothing", nil, anon()); r.status != 404 || r.errText(t) == "" {
		t.Errorf("unknown API path under base: %d %q", r.status, r.body)
	}
}

func TestNestedBase(t *testing.T) {
	e := newEnv(t, withBase("/apps/agos"))
	if r := e.do("GET", "/apps/agos/api/me", nil, anon()); r.status != 200 {
		t.Errorf("nested /api/me = %d", r.status)
	}
	if r := e.do("GET", "/apps/agos", nil, anon()); r.status != 308 || r.header.Get("Location") != "/apps/agos/" {
		t.Errorf("nested redirect: %d %q", r.status, r.header.Get("Location"))
	}
	for _, p := range []string{"/apps/", "/apps", "/agos/", "/api/me"} {
		if r := e.do("GET", p, nil, anon()); r.status != 404 {
			t.Errorf("GET %s = %d, want 404", p, r.status)
		}
	}
}

func TestBaseKeepsSecurityHeadersAndTheXAgosRule(t *testing.T) {
	e := newEnv(t, withBase("/agos"))
	for _, p := range []string{"/agos/", "/agos/api/me", "/nope", "/agos"} {
		r := e.do("GET", p, nil, anon())
		if got := r.header.Get("Content-Security-Policy"); got != "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'" {
			t.Errorf("GET %s: CSP = %q", p, got)
		}
		if r.header.Get("X-Frame-Options") != "DENY" || r.header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: missing security headers", p)
		}
	}
	if r := e.do("GET", "/agos/api/me", nil, anon()); r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("API under base is cached: %q", r.header.Get("Cache-Control"))
	}
	if r := e.do("POST", "/agos/api/login", `{}`, anon(), noCSRF()); r.status != 403 {
		t.Errorf("POST without X-Agos under base = %d, want 403", r.status)
	}
}

func TestIndexUnderABaseCarriesTheBaseAndNoInlineScript(t *testing.T) {
	e := newEnv(t, withBase("/agos"))
	body := string(e.do("GET", "/agos/", nil, anon()).body)
	for _, want := range []string{
		`<meta name="agos-base" content="/agos"`,
		`href="/agos/favicon.svg"`, `src="/agos/theme.js"`, `src="/agos/assets/app-abc.js"`, `href="/agos/assets/app-abc.css"`,
		`href="#main"`, // an in-page link stays in-page
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index under /agos lacks %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, `="./`) {
		t.Errorf("a relative URL is left in the index:\n%s", body)
	}
	// No inline script, so the policy stays as strict as before.
	for _, part := range strings.Split(body, "<script")[1:] {
		tag := part[:strings.Index(part, ">")]
		if !strings.Contains(tag, "src=") {
			t.Errorf("inline script in the index: <script%s>", tag)
		}
	}
	// The deep link and /index.html carry it too.
	for _, p := range []string{"/agos/torrents/abc", "/agos/index.html"} {
		if b := string(e.do("GET", p, nil, anon()).body); !strings.Contains(b, `content="/agos"`) {
			t.Errorf("%s lacks the base meta", p)
		}
	}
}

func TestIndexAtTheRootIsAsBeforeApartFromAbsoluteURLs(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.Static = baseStatic })
	body := string(e.do("GET", "/", nil, anon()).body)
	if strings.Contains(body, "agos-base") || strings.Contains(body, `="./`) {
		t.Errorf("root index: %s", body)
	}
	for _, want := range []string{`href="/favicon.svg"`, `src="/theme.js"`, `src="/assets/app-abc.js"`, `href="/assets/app-abc.css"`} {
		if !strings.Contains(body, want) {
			t.Errorf("root index lacks %s", want)
		}
	}
}

func TestCookieIsScopedToTheBaseAndNamedForIt(t *testing.T) {
	signUp := func(e *env, prefix string) *http.Cookie {
		r := e.do("POST", prefix+"/api/setup", map[string]string{"name": testName, "password": testPass}, anon())
		if r.status != 200 {
			t.Fatalf("setup: %d %s", r.status, r.body)
		}
		cs := (&http.Response{Header: r.header}).Cookies()
		if len(cs) != 1 {
			t.Fatalf("cookies: %v", cs)
		}
		return cs[0]
	}
	a := newEnv(t, withBase("/agos"))
	ca := signUp(a, "/agos")
	if ca.Path != "/agos/" || !ca.HttpOnly || ca.Name == "agos_session" || !strings.HasPrefix(ca.Name, "agos_session_") {
		t.Errorf("cookie under /agos: %+v", ca)
	}
	b := newEnv(t, withBase("/apps/agos"))
	cb := signUp(b, "/apps/agos")
	if cb.Path != "/apps/agos/" || cb.Name == ca.Name {
		t.Errorf("a second base shares the cookie name: %q and %q (path %q)", ca.Name, cb.Name, cb.Path)
	}
	// What one base issued does not sign in on the other, even with the same
	// token under the other's name.
	if r := a.do("GET", "/agos/api/me", nil, withCookie(cb)); strings.Contains(string(r.body), testName) {
		t.Errorf("a cookie from another base signed in: %s", r.body)
	}
	if r := a.do("GET", "/agos/api/me", nil, withCookie(&http.Cookie{Name: "agos_session", Value: ca.Value})); strings.Contains(string(r.body), testName) {
		t.Errorf("the root cookie name signed in under a base: %s", r.body)
	}
	if r := a.do("GET", "/agos/api/me", nil, withCookie(ca)); !strings.Contains(string(r.body), testName) {
		t.Errorf("the cookie its own base issued does not sign in: %s", r.body)
	}
	// Sign out clears the cookie on the same path and name.
	out := a.do("POST", "/agos/api/logout", nil, withCookie(ca))
	cs := (&http.Response{Header: out.header}).Cookies()
	if out.status != 204 || len(cs) != 1 || cs[0].Name != ca.Name || cs[0].Path != "/agos/" || cs[0].MaxAge >= 0 {
		t.Errorf("logout under base: %d %v", out.status, cs)
	}
}

func TestRootCookieIsUnchanged(t *testing.T) {
	e := newEnv(t)
	r := e.do("POST", "/api/setup", map[string]string{"name": testName, "password": testPass}, anon())
	c := sessionCookie(t, r)
	if c == nil || c.Path != "/" {
		t.Errorf("root cookie: %+v", c)
	}
}

func TestBasicAuthHeaderFromAProxyIsIgnored(t *testing.T) {
	e := newEnv(t, withBase("/agos"))
	basic := hdr("Authorization", "Basic dXNlcjpwYXNz")
	if r := e.do("GET", "/agos/api/me", nil, anon(), basic); r.status != 200 {
		t.Errorf("/me with a Basic header = %d", r.status)
	}
	if r := e.do("GET", "/agos/", nil, basic); r.status != 200 {
		t.Errorf("index with a Basic header = %d", r.status)
	}
	if r := e.do("POST", "/agos/api/setup", map[string]string{"name": testName, "password": testPass}, anon(), basic); r.status != 200 {
		t.Errorf("setup with a Basic header = %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/agos/api/home", nil, anon(), basic); r.status != 401 || r.errText(t) != "Sign in to continue." {
		t.Errorf("a Basic header must not sign anyone in: %d %s", r.status, r.body)
	}
}

// The password change reads the session cookie to keep this session signed in.
// Under a base the cookie has the base's own name.
func TestPasswordChangeWorksUnderABase(t *testing.T) {
	e := newEnv(t, withBase("/agos"))
	r := e.do("POST", "/agos/api/setup", map[string]string{"name": testName, "password": testPass}, anon())
	cs := (&http.Response{Header: r.header}).Cookies()
	if r.status != 200 || len(cs) != 1 {
		t.Fatalf("setup: %d %v", r.status, cs)
	}
	const newPass = "a different long phrase"
	if r := e.do("POST", "/agos/api/password", map[string]string{"current": testPass, "new": newPass}, anon(), withCookie(cs[0])); r.status != 204 {
		t.Fatalf("password change under a base = %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/agos/api/me", nil, anon(), withCookie(cs[0])); !strings.Contains(string(r.body), testName) {
		t.Errorf("the session that changed the password was signed out: %s", r.body)
	}
	if r := e.do("POST", "/agos/api/login", map[string]string{"name": testName, "password": newPass}, anon()); r.status != 200 {
		t.Errorf("sign-in with the new password = %d %s", r.status, r.body)
	}
}
