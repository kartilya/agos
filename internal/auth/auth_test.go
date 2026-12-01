package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"getagos.app/agos/internal/db"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newService(t *testing.T) (*Service, *db.DB, *clock) {
	t.Helper()
	BcryptCost = bcrypt.MinCost
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	return New(d, c.Now), d, c
}

func tokenHash(t *testing.T, token string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("token is not base64url: %v", err)
	}
	if len(raw) != 32 {
		t.Fatalf("token is %d bytes, want 32", len(raw))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestSetupCreatesOneUserAndASession(t *testing.T) {
	s, d, c := newService(t)
	need, err := s.SetupNeeded()
	if err != nil || !need {
		t.Fatalf("SetupNeeded = %v, %v; want true", need, err)
	}
	token, err := s.Setup("tala", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if need, _ := s.SetupNeeded(); need {
		t.Error("SetupNeeded stays true after setup")
	}
	// The database holds the hash of the token, never the token.
	id, ok, err := d.SessionUser(tokenHash(t, token), c.Now().Unix())
	if err != nil || !ok {
		t.Fatalf("session not stored under the SHA-256 of the token: %v %v", ok, err)
	}
	if _, ok, _ := d.SessionUser(token, c.Now().Unix()); ok {
		t.Error("the raw token is stored")
	}
	_, hash, _, _ := d.UserByName("tala")
	if strings.Contains(hash, "correct horse") || bcrypt.CompareHashAndPassword([]byte(hash), []byte("correct horse battery")) != nil {
		t.Error("password is not stored as a bcrypt hash")
	}
	if u, ok := s.Authenticate(token); !ok || u.ID != id || u.Name != "tala" {
		t.Errorf("Authenticate = %+v, %v", u, ok)
	}
	if _, err := s.Setup("second", "another long password"); !errors.Is(err, ErrSetupDone) {
		t.Errorf("second setup = %v, want ErrSetupDone", err)
	}
}

func TestSetupRaceCreatesExactlyOneUser(t *testing.T) {
	s, d, _ := newService(t)
	var wg sync.WaitGroup
	var ok, done atomic.Int32
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.Setup("user"+string(rune('a'+i)), "long enough password")
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrSetupDone):
				done.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok.Load() != 1 || done.Load() != 15 {
		t.Errorf("%d succeeded, %d refused; want 1 and 15", ok.Load(), done.Load())
	}
	if n, _ := d.UserCount(); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
}

func TestPasswordRules(t *testing.T) {
	s, _, _ := newService(t)
	cases := []struct {
		name, pass, want string
	}{
		{"tala", "short", "at least 10"},
		{"tala", strings.Repeat("a", 73), "72"},
		{"", "long enough password", "name"},
		{"   ", "long enough password", "name"},
		{strings.Repeat("n", 101), "long enough password", "name"},
	}
	for _, c := range cases {
		_, err := s.Setup(c.name, c.pass)
		var ve *InputError
		if !errors.As(err, &ve) || !strings.Contains(ve.Error(), c.want) {
			t.Errorf("Setup(%q, %d chars) = %v, want an InputError mentioning %q", c.name, len(c.pass), err, c.want)
		}
	}
	// Exactly 72 bytes is the longest allowed.
	if _, err := s.Setup("tala", strings.Repeat("a", 72)); err != nil {
		t.Errorf("72-byte password refused: %v", err)
	}
}

func TestLoginRightAndWrong(t *testing.T) {
	s, _, _ := newService(t)
	if _, err := s.Setup("Tala", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Login("tala", "correct horse battery") // names ignore case
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Authenticate(tok); !ok {
		t.Error("login token is not a session")
	}
	for _, c := range [][2]string{
		{"tala", "wrong password!"}, {"nobody", "correct horse battery"}, {"", ""},
		{"tala", strings.Repeat("a", 200)},
	} {
		if _, err := s.Login(c[0], c[1]); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("Login(%q) = %v, want ErrInvalidCredentials", c[0], err)
		}
	}
}

func TestUnknownUserCostsABcryptCompare(t *testing.T) {
	s, _, _ := newService(t)
	s.Setup("tala", "correct horse battery")
	var n atomic.Int32
	s.compare = func(h, p []byte) error { n.Add(1); return bcrypt.CompareHashAndPassword(h, p) }
	s.Login("tala", "wrong password!")
	known := n.Load()
	n.Store(0)
	s.Login("nobody", "wrong password!")
	if known != 1 || n.Load() != 1 {
		t.Errorf("bcrypt compares: known user %d, unknown user %d; want 1 and 1", known, n.Load())
	}
}

func TestSessionsExpireAndLogoutDeletes(t *testing.T) {
	s, d, c := newService(t)
	tok, _ := s.Setup("tala", "correct horse battery")
	other, _ := s.Login("tala", "correct horse battery")

	c.Advance(SessionLifetime - time.Minute)
	if _, ok := s.Authenticate(tok); !ok {
		t.Error("session ended early")
	}
	c.Advance(2 * time.Minute)
	if _, ok := s.Authenticate(tok); ok {
		t.Error("session outlived 30 days")
	}
	// A login clears out sessions that have expired.
	third, _ := s.Login("tala", "correct horse battery")
	if _, ok, _ := d.SessionUser(tokenHash(t, other), 0); ok {
		t.Error("an expired session row is still stored")
	}
	s.Logout(third)
	if _, ok := s.Authenticate(third); ok {
		t.Error("session survives logout")
	}
	s.Logout("not a token") // must not panic
}

func TestAuthenticateRejectsMalformedTokens(t *testing.T) {
	s, _, _ := newService(t)
	s.Setup("tala", "correct horse battery")
	for _, tok := range []string{"", "abc", "!!!!", strings.Repeat("A", 43), strings.Repeat("A", 100)} {
		if _, ok := s.Authenticate(tok); ok {
			t.Errorf("Authenticate(%q) succeeded", tok)
		}
	}
}

func TestTokensAreRandom(t *testing.T) {
	s, _, _ := newService(t)
	a, _ := s.Setup("tala", "correct horse battery")
	b, _ := s.Login("tala", "correct horse battery")
	if a == b {
		t.Error("two sessions share a token")
	}
}
