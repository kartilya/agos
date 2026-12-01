// Package auth holds Agos's users, passwords and sessions. Passwords are
// stored as bcrypt hashes; a session's token exists only in the browser's
// cookie, and the database keeps the SHA-256 of it.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"getagos.app/agos/internal/db"
)

// BcryptCost is the work factor for new password hashes. It is a variable so
// tests can lower it.
var BcryptCost = 12

const (
	// SessionLifetime is how long a login lasts.
	SessionLifetime = 30 * 24 * time.Hour

	minPasswordChars = 10
	// maxPasswordBytes is bcrypt's limit: it ignores everything after byte 72.
	maxPasswordBytes = 72
	maxNameChars     = 100
	tokenBytes       = 32
)

var (
	// ErrSetupDone means a user already exists, so first-run setup is closed.
	ErrSetupDone = errors.New("auth: setup is already done")
	// ErrInvalidCredentials is returned for an unknown name and a wrong
	// password alike, so a caller cannot tell which names exist.
	ErrInvalidCredentials = errors.New("auth: name and password do not match")
)

// InputError is a name or password the user must change. Its text is a plain
// sentence fit to show.
type InputError struct{ msg string }

func (e *InputError) Error() string { return e.msg }

// User is a signed-in user.
type User struct {
	ID   int64
	Name string
}

// Service creates users and sessions.
type Service struct {
	db    *db.DB
	clock func() time.Time
	// compare is bcrypt.CompareHashAndPassword; tests count its calls.
	compare func(hash, password []byte) error
	dummy   []byte // a hash to check against when the name is unknown

	setupMu sync.Mutex
}

// New returns a Service. clock gives the time for session expiry.
func New(d *db.DB, clock func() time.Time) *Service {
	dummy, err := bcrypt.GenerateFromPassword([]byte("agos: nobody has this password"), BcryptCost)
	if err != nil {
		panic("auth: cannot make a bcrypt hash: " + err.Error())
	}
	return &Service{db: d, clock: clock, compare: bcrypt.CompareHashAndPassword, dummy: dummy}
}

// SetupNeeded reports whether no user exists yet.
func (s *Service) SetupNeeded() (bool, error) {
	n, err := s.db.UserCount()
	return n == 0, err
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", &InputError{"Choose a name."}
	case utf8.RuneCountInString(name) > maxNameChars:
		return "", &InputError{"That name is too long: use 100 characters or fewer."}
	}
	return name, nil
}

func checkPassword(password string) error {
	switch {
	case utf8.RuneCountInString(password) < minPasswordChars:
		return &InputError{"Use at least 10 characters for the password."}
	case len(password) > maxPasswordBytes:
		return &InputError{"That password is too long: use 72 bytes or fewer."}
	}
	return nil
}

// Setup creates the first user and signs them in, returning the session
// token. It fails with ErrSetupDone once any user exists; two calls at once
// create one user between them.
func (s *Service) Setup(name, password string) (string, error) {
	if need, err := s.SetupNeeded(); err != nil {
		return "", err
	} else if !need {
		return "", ErrSetupDone
	}
	name, err := checkName(name)
	if err != nil {
		return "", err
	}
	if err := checkPassword(password); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), BcryptCost)
	if err != nil {
		return "", err
	}

	// The count and the insert happen under one lock, so a second request
	// that passed the check above fails here.
	s.setupMu.Lock()
	need, err := s.SetupNeeded()
	if err != nil || !need {
		s.setupMu.Unlock()
		if err == nil {
			err = ErrSetupDone
		}
		return "", err
	}
	id, err := s.db.CreateUser(name, string(hash))
	s.setupMu.Unlock()
	if err != nil {
		return "", err
	}
	return s.newSession(id)
}

// Login checks the password and returns a new session token. An unknown name
// costs the same bcrypt work as a wrong password.
func (s *Service) Login(name, password string) (string, error) {
	id, hash, ok, err := s.db.UserByName(strings.TrimSpace(name))
	if err != nil {
		return "", err
	}
	if !ok {
		hash = string(s.dummy)
	}
	pw := []byte(password)
	tooLong := len(pw) > maxPasswordBytes
	if tooLong {
		// Never let a longer string match by its first 72 bytes.
		pw = pw[:maxPasswordBytes]
	}
	cmpErr := s.compare([]byte(hash), pw)
	if !ok || tooLong || cmpErr != nil {
		return "", ErrInvalidCredentials
	}
	return s.newSession(id)
}

func (s *Service) newSession(userID int64) (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	now := s.clock()
	if err := s.db.DeleteExpiredSessions(now.Unix()); err != nil {
		slog.Warn("auth: removing expired sessions", "err", err)
	}
	if err := s.db.CreateSession(hashToken(raw), userID, now.Add(SessionLifetime).Unix()); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashToken(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// decode turns a cookie value into the token's bytes; ok is false for
// anything that is not a 32-byte base64url string.
func decode(token string) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	return raw, err == nil && len(raw) == tokenBytes
}

// Authenticate returns the user a session token belongs to.
func (s *Service) Authenticate(token string) (User, bool) {
	raw, ok := decode(token)
	if !ok {
		return User{}, false
	}
	id, ok, err := s.db.SessionUser(hashToken(raw), s.clock().Unix())
	if err != nil || !ok {
		return User{}, false
	}
	name, ok, err := s.db.UserName(id)
	if err != nil || !ok {
		return User{}, false
	}
	return User{ID: id, Name: name}, true
}

// ChangePassword sets a new password for the user, after checking the current
// one, and ends every session of the user except the one with token. A wrong
// current password is ErrInvalidCredentials; a new one that is too short or too
// long is an *InputError.
func (s *Service) ChangePassword(userID int64, current, next, token string) error {
	hash, ok, err := s.db.PasswordHash(userID)
	if err != nil {
		return err
	}
	pw := []byte(current)
	tooLong := len(pw) > maxPasswordBytes
	if tooLong {
		pw = pw[:maxPasswordBytes]
	}
	if !ok {
		hash = string(s.dummy)
	}
	cmpErr := s.compare([]byte(hash), pw)
	if !ok || tooLong || cmpErr != nil {
		return ErrInvalidCredentials
	}
	if err := checkPassword(next); err != nil {
		return err
	}
	raw, ok := decode(token)
	if !ok {
		return ErrInvalidCredentials
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(next), BcryptCost)
	if err != nil {
		return err
	}
	return s.db.SetPasswordKeepingSession(userID, string(newHash), hashToken(raw))
}

// Logout ends the session; an unknown token is ignored.
func (s *Service) Logout(token string) {
	raw, ok := decode(token)
	if !ok {
		return
	}
	if err := s.db.DeleteSession(hashToken(raw)); err != nil {
		slog.Warn("auth: deleting session", "err", err)
	}
}
