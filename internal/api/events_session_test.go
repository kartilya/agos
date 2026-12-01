package api

import (
	"net/http"
	"testing"
	"time"

	"getagos.app/agos/internal/auth"
)

func liveEnv(t *testing.T) *env {
	e := newEnv(t, func(d *Deps) { d.KeepAlive = 20 * time.Millisecond })
	e.signIn()
	return e
}

// A stream used to run until the browser closed it, whatever happened to the
// session that opened it.
func TestEventsEndWhenAPasswordChangeEndsTheirSession(t *testing.T) {
	e := liveEnv(t)
	other := &http.Cookie{Name: "agos_session", Value: e.secondSession()}
	s := e.events(withCookie(other))
	if m := s.next(t); m.Event != "snapshot" {
		t.Fatalf("first message is %q", m.Event)
	}
	if r := e.do("POST", "/api/password", map[string]string{"current": testPass, "new": "a different long phrase"}); r.status != 204 {
		t.Fatalf("password change: %d %s", r.status, r.body)
	}
	if !s.ended() {
		t.Error("after a password change" + ": the stream stayed open")
	}
}

func TestEventsEndAfterSignOut(t *testing.T) {
	e := liveEnv(t)
	s := e.events()
	s.next(t)
	if r := e.do("POST", "/api/logout", nil); r.status != 204 {
		t.Fatalf("logout: %d", r.status)
	}
	if !s.ended() {
		t.Error("after signing out" + ": the stream stayed open")
	}
}

func TestEventsEndWhenTheSessionExpires(t *testing.T) {
	e := liveEnv(t)
	s := e.events()
	s.next(t)
	e.clock.Advance(auth.SessionLifetime + time.Second)
	if !s.ended() {
		t.Error("after the session's lifetime" + ": the stream stayed open")
	}
}

// A session in good standing keeps its stream across many keep-alives, and
// the session that changed the password keeps its own.
func TestEventsStayOpenForALiveSession(t *testing.T) {
	e := liveEnv(t)
	s := e.events()
	s.next(t)
	if r := e.do("POST", "/api/password", map[string]string{"current": testPass, "new": "a different long phrase"}); r.status != 204 {
		t.Fatalf("password change: %d %s", r.status, r.body)
	}
	for i := 0; i < 10; i++ {
		if m := s.next(t); m.Comment == "" {
			t.Fatalf("want keep-alive %d, got %+v", i, m)
		}
	}
}
