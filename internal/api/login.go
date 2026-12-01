package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"getagos.app/agos/internal/auth"
)

type credentials struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (s *server) sessionCookie(r *http.Request, token string, life time.Duration) *http.Cookie {
	c := &http.Cookie{
		Name: s.cookie, Value: token, Path: cookiePath(s.deps.Base), HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: auth.IsHTTPS(r),
	}
	if life > 0 {
		c.MaxAge = int(life.Seconds())
		c.Expires = s.deps.Clock().Add(life)
	} else {
		c.MaxAge = -1
		c.Expires = time.Unix(0, 0)
	}
	return c
}

// signedIn sets the cookie and answers with the user's name.
func (s *server) signedIn(w http.ResponseWriter, r *http.Request, token string) {
	u, ok := s.deps.Auth.Authenticate(token)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	http.SetCookie(w, s.sessionCookie(r, token, auth.SessionLifetime))
	writeJSON(w, http.StatusOK, map[string]string{"user": u.Name})
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	token, err := s.deps.Auth.Setup(c.Name, c.Password)
	var input *auth.InputError
	switch {
	case errors.As(err, &input):
		writeError(w, http.StatusBadRequest, input.Error())
	case errors.Is(err, auth.ErrSetupDone):
		writeError(w, http.StatusForbidden, "Agos is already set up. Sign in instead.")
	case err != nil:
		s.log().Error("setup failed", "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
	default:
		s.signedIn(w, r, token)
	}
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	key := auth.ClientAddr(r)
	// Reserve the attempt before the (slow) password check, so parallel
	// requests are counted as they arrive, not after they have all been checked.
	if wait := s.limiter.Begin(key); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "Too many sign-in attempts. Try again in a minute.")
		return
	}
	var c credentials
	if !readJSON(w, r, &c) {
		s.limiter.Release(key)
		return
	}
	token, err := s.deps.Auth.Login(c.Name, c.Password)
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.limiter.Fail(key)
		writeError(w, http.StatusUnauthorized, "That name and password don't match.")
	case err != nil:
		s.limiter.Release(key)
		s.log().Error("login failed", "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
	default:
		s.limiter.Release(key)
		s.signedIn(w, r, token)
	}
}

func (s *server) logout(w http.ResponseWriter, r *http.Request, _ auth.User) {
	if c, err := r.Cookie(s.cookie); err == nil {
		s.deps.Auth.Logout(c.Value)
	}
	http.SetCookie(w, s.sessionCookie(r, "", 0))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	need, err := s.deps.Auth.SetupNeeded()
	if err != nil {
		s.log().Error("reading users", "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	var user *string
	if u, ok := s.user(r); ok {
		user = &u.Name
	}
	c := s.deps.Client
	writeJSON(w, http.StatusOK, map[string]any{
		"setupNeeded": need, "user": user,
		// Present before sign-in, so the sign-in page can name the client.
		"client": map[string]any{"kind": c.Kind(), "name": c.Name(), "can": c.Capabilities()},
	})
}
