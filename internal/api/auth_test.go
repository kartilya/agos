package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type me struct {
	SetupNeeded bool    `json:"setupNeeded"`
	User        *string `json:"user"`
}

func TestMeBeforeAndAfterSetup(t *testing.T) {
	e := newEnv(t)
	var m me
	e.do("GET", "/api/me", nil).json(t, &m)
	if !m.SetupNeeded || m.User != nil {
		t.Errorf("fresh install: %+v", m)
	}
	e.signIn()
	e.do("GET", "/api/me", nil).json(t, &m)
	if m.SetupNeeded || m.User == nil || *m.User != testName {
		t.Errorf("signed in: %+v", m)
	}
	e.do("GET", "/api/me", nil, anon()).json(t, &m)
	if m.SetupNeeded || m.User != nil {
		t.Errorf("signed out after setup: %+v", m)
	}
}

func TestSetupWorksOnceThenForbidden(t *testing.T) {
	e := newEnv(t)
	body := map[string]string{"name": testName, "password": testPass}
	if r := e.do("POST", "/api/setup", body); r.status != 200 {
		t.Fatalf("first setup: %d %s", r.status, r.body)
	}
	r := e.do("POST", "/api/setup", map[string]string{"name": "other", "password": "another long password"})
	if r.status != 403 || r.errText(t) == "" {
		t.Errorf("second setup: %d %s", r.status, r.body)
	}
}

func TestSetupValidation(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		body any
		want string
	}{
		{map[string]string{"name": "tala", "password": "short"}, "at least 10"},
		{map[string]string{"name": "tala", "password": strings.Repeat("x", 73)}, "72"},
		{map[string]string{"name": "", "password": testPass}, "name"},
		{`{"name":"tala"`, "read"},
	}
	for _, c := range cases {
		r := e.do("POST", "/api/setup", c.body)
		if r.status != 400 || !strings.Contains(r.errText(t), c.want) {
			t.Errorf("%v: %d %s, want 400 mentioning %q", c.body, r.status, r.body, c.want)
		}
	}
	var m me
	e.do("GET", "/api/me", nil).json(t, &m)
	if !m.SetupNeeded {
		t.Error("a refused setup created a user")
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	c := e.cookie
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != 30*24*3600 {
		t.Errorf("cookie = %+v", c)
	}
	if c.Secure {
		t.Error("Secure over plain HTTP")
	}
	r := e.do("POST", "/api/login", map[string]string{"name": testName, "password": testPass},
		anon(), hdr("X-Forwarded-Proto", "https"))
	if c := sessionCookie(t, r); c == nil || !c.Secure {
		t.Errorf("behind an HTTPS proxy the cookie is not Secure: %+v", c)
	}
}

func TestSessionIsStoredAsAHash(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	raw, err := base64.RawURLEncoding.DecodeString(e.cookie.Value)
	if err != nil || len(raw) != 32 {
		t.Fatalf("cookie is %d bytes of base64url (%v), want 32", len(raw), err)
	}
	sum := sha256.Sum256(raw)
	if _, ok, _ := e.db.SessionUser(hex.EncodeToString(sum[:]), e.clock.Now().Unix()); !ok {
		t.Error("no session row under the SHA-256 of the token")
	}
	if _, ok, _ := e.db.SessionUser(e.cookie.Value, e.clock.Now().Unix()); ok {
		t.Error("the token itself is stored")
	}
}

func TestEverythingButSetupLoginMeNeedsASession(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/events"},
		{"GET", "/api/torrents/H1/files"},
		{"GET", "/api/torrents/H1/peers"},
		{"GET", "/api/torrents/H1/trackers"},
		{"GET", "/api/torrents/H1/info"},
		{"GET", "/api/torrents/H1/file"},
		{"GET", "/api/feeds/1/items"},
		{"POST", "/api/feed-items/1/grab"},
		{"POST", "/api/actions"},
		{"POST", "/api/logout"},
	} {
		r := e.do(c.method, c.path, map[string]any{}, anon())
		if r.status != 401 || r.errText(t) == "" {
			t.Errorf("%s %s without a cookie: %d %s", c.method, c.path, r.status, r.body)
		}
		r = e.do(c.method, c.path, map[string]any{}, withCookie(&http.Cookie{Name: "agos_session", Value: "bogus"}))
		if r.status != 401 {
			t.Errorf("%s %s with a bogus cookie: %d", c.method, c.path, r.status)
		}
	}
}

func TestMissingXAgosIsForbidden(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	login := map[string]string{"name": testName, "password": testPass}
	for _, c := range []struct {
		path string
		body any
	}{
		{"/api/setup", login}, {"/api/login", login}, {"/api/logout", nil}, {"/api/actions", map[string]any{}},
	} {
		r := e.do("POST", c.path, c.body, noCSRF())
		if r.status != 403 {
			t.Errorf("POST %s without X-Agos: %d %s", c.path, r.status, r.body)
		}
		if r := e.do("POST", c.path, c.body, hdr("X-Agos", "0")); r.status != 403 {
			t.Errorf("POST %s with X-Agos: 0: %d", c.path, r.status)
		}
	}
	// A failed CSRF check must not count as a login attempt or log anyone in.
	if r := e.do("GET", "/api/me", nil); r.status != 200 {
		t.Errorf("GET needs no header: %d", r.status)
	}
	if r := e.do("DELETE", "/api/actions", nil, noCSRF()); r.status != 403 {
		t.Errorf("DELETE without header: %d", r.status)
	}
}

func TestLoginAndLogout(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r := e.do("POST", "/api/login", map[string]string{"name": "TALA", "password": testPass}, anon())
	c := sessionCookie(t, r)
	if r.status != 200 || c == nil {
		t.Fatalf("login: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/api/torrents/NOPE/files", nil, withCookie(c)); r.status != 404 {
		t.Errorf("signed in, unknown torrent: %d", r.status)
	}
	out := e.do("POST", "/api/logout", nil, withCookie(c))
	if out.status != 204 {
		t.Fatalf("logout: %d %s", out.status, out.body)
	}
	cleared := sessionCookie(t, out)
	if cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" || cleared.Path != "/" {
		t.Errorf("logout does not clear the cookie: %+v", cleared)
	}
	if r := e.do("GET", "/api/torrents/NOPE/files", nil, withCookie(c)); r.status != 401 {
		t.Errorf("the session works after logout: %d", r.status)
	}
	// The other session is untouched.
	if r := e.do("GET", "/api/torrents/NOPE/files", nil); r.status != 404 {
		t.Errorf("logout ended another session: %d", r.status)
	}
}

func TestSessionExpires(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.clock.Advance(30*24*time.Hour + time.Minute)
	if r := e.do("GET", "/api/torrents/NOPE/files", nil); r.status != 401 {
		t.Errorf("expired session: %d", r.status)
	}
}

func TestUnknownUserLooksLikeAWrongPassword(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	a := e.do("POST", "/api/login", map[string]string{"name": testName, "password": "not the password"}, anon())
	b := e.do("POST", "/api/login", map[string]string{"name": "nobody", "password": "not the password"}, anon())
	if a.status != 401 || a.status != b.status || string(a.body) != string(b.body) {
		t.Errorf("known user: %d %s; unknown user: %d %s", a.status, a.body, b.status, b.body)
	}
	if strings.Contains(strings.ToLower(string(a.body)), "user") {
		t.Errorf("message hints at users: %s", a.body)
	}
}

func TestFiveWrongPasswordsLockTheAddressOutForAMinute(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	bad := map[string]string{"name": testName, "password": "wrong password!"}
	good := map[string]string{"name": testName, "password": testPass}
	for i := 0; i < 5; i++ {
		if r := e.do("POST", "/api/login", bad, anon()); r.status != 401 {
			t.Fatalf("attempt %d: %d", i+1, r.status)
		}
	}
	r := e.do("POST", "/api/login", good, anon())
	if r.status != 429 || r.header.Get("Retry-After") == "" || r.errText(t) == "" {
		t.Errorf("sixth attempt: %d %v %s", r.status, r.header, r.body)
	}
	// Another address is not affected, and a blocked one is not told anything
	// about the password.
	if r := e.do("POST", "/api/login", good, anon(), hdr("X-Forwarded-For", "198.51.100.7")); r.status != 200 {
		t.Errorf("another address: %d", r.status)
	}
	e.clock.Advance(61 * time.Second)
	if r := e.do("POST", "/api/login", good, anon()); r.status != 200 {
		t.Errorf("after the minute: %d %s", r.status, r.body)
	}
}

func TestSuccessfulLoginDoesNotClearFailures(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	bad := map[string]string{"name": testName, "password": "wrong password!"}
	good := map[string]string{"name": testName, "password": testPass}
	for i := 0; i < 4; i++ {
		e.do("POST", "/api/login", bad, anon())
	}
	if r := e.do("POST", "/api/login", good, anon()); r.status != 200 {
		t.Fatalf("good login: %d", r.status)
	}
	e.do("POST", "/api/login", bad, anon()) // the fifth failure of the window
	if r := e.do("POST", "/api/login", good, anon()); r.status != 429 {
		t.Errorf("a success reset the count: %d", r.status)
	}
}

func TestRotatingTheFirstForwardedEntryDoesNotDodgeTheLimit(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	bad := map[string]string{"name": testName, "password": "wrong password!"}
	for i := 0; i < 5; i++ {
		e.do("POST", "/api/login", bad, anon(), hdr("X-Forwarded-For", "1.2.3."+string(rune('1'+i))+", 9.9.9.9"))
	}
	if r := e.do("POST", "/api/login", bad, anon(), hdr("X-Forwarded-For", "1.2.3.99, 9.9.9.9")); r.status != 429 {
		t.Errorf("rotating the first entry dodged the limit: %d", r.status)
	}
}

func TestRateLimitUsesTheForwardedAddressFromALoopbackProxy(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	bad := map[string]string{"name": testName, "password": "wrong password!"}
	for i := 0; i < 5; i++ {
		e.do("POST", "/api/login", bad, anon(), hdr("X-Forwarded-For", "198.51.100.7"))
	}
	if r := e.do("POST", "/api/login", bad, anon(), hdr("X-Forwarded-For", "198.51.100.7")); r.status != 429 {
		t.Errorf("same forwarded address: %d", r.status)
	}
	if r := e.do("POST", "/api/login", bad, anon(), hdr("X-Forwarded-For", "198.51.100.8")); r.status != 401 {
		t.Errorf("different forwarded address: %d", r.status)
	}
}

func TestConcurrentWrongPasswordsAreCountedBeforeBcryptRuns(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	bad := map[string]string{"name": testName, "password": "wrong password!"}
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.do("POST", "/api/login", bad, anon())
			mu.Lock()
			codes[r.status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	// A 401 means the password was checked. At most five may be.
	if codes[401] > 5 || codes[401]+codes[429] != 20 {
		t.Errorf("status counts = %v, want at most five 401s and the rest 429", codes)
	}
}
