package auth

import (
	"crypto/tls"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestLimiterBlocksAfterFiveFailuresForAMinute(t *testing.T) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	l := NewLimiter(5, time.Minute, c.Now)
	for i := 0; i < 4; i++ {
		l.Fail("a")
		if wait := l.Blocked("a"); wait != 0 {
			t.Fatalf("blocked after %d failures", i+1)
		}
	}
	l.Fail("a")
	if wait := l.Blocked("a"); wait <= 0 || wait > time.Minute {
		t.Fatalf("Blocked = %v after five failures, want up to a minute", wait)
	}
	if l.Blocked("b") != 0 {
		t.Error("another address is blocked")
	}
	c.Advance(59 * time.Second)
	if l.Blocked("a") == 0 {
		t.Error("unblocked early")
	}
	c.Advance(2 * time.Second)
	if l.Blocked("a") != 0 {
		t.Error("still blocked after the minute")
	}
}

func TestLimiterWindowSlides(t *testing.T) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	l := NewLimiter(5, time.Minute, c.Now)
	for i := 0; i < 4; i++ {
		l.Fail("a")
	}
	c.Advance(61 * time.Second) // those four are now old
	l.Fail("a")
	if l.Blocked("a") != 0 {
		t.Error("old failures still count")
	}
}

func TestLimiterPrunesOldEntries(t *testing.T) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	l := NewLimiter(5, time.Minute, c.Now)
	for i := 0; i < 100; i++ {
		l.Fail(string(rune('a' + i)))
	}
	c.Advance(3 * time.Minute)
	l.Fail("fresh")
	if n := l.size(); n != 1 {
		t.Errorf("%d entries kept, want 1", n)
	}
}

func req(remote string, hdr map[string]string) *http.Request {
	r, _ := http.NewRequest("GET", "http://x/", nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestClientAddr(t *testing.T) {
	cases := []struct {
		name  string
		r     *http.Request
		addr  string
		https bool
	}{
		{"direct", req("203.0.113.9:4444", nil), "203.0.113.9", false},
		{"remote spoofing xff", req("203.0.113.9:4444", map[string]string{"X-Forwarded-For": "1.2.3.4", "X-Forwarded-Proto": "https"}), "203.0.113.9", false},
		{"proxy on loopback", req("127.0.0.1:5555", map[string]string{"X-Forwarded-For": "10.0.0.1, 198.51.100.7", "X-Forwarded-Proto": "https"}), "198.51.100.7", true},
		{"client-forged first entry", req("127.0.0.1:5555", map[string]string{"X-Forwarded-For": "1.2.3.4, 9.9.9.9"}), "9.9.9.9", false},
		{"spaces trimmed", req("127.0.0.1:5555", map[string]string{"X-Forwarded-For": "1.2.3.4 ,   9.9.9.9  "}), "9.9.9.9", false},
		{"last entry junk", req("127.0.0.1:5555", map[string]string{"X-Forwarded-For": "1.2.3.4, junk"}), "127.0.0.1", false},
		{"empty header", req("127.0.0.1:5555", map[string]string{"X-Forwarded-For": " "}), "127.0.0.1", false},
		{"loopback v6", req("[::1]:5555", map[string]string{"X-Forwarded-For": "198.51.100.7"}), "198.51.100.7", false},
		{"loopback without header", req("127.0.0.1:5555", nil), "127.0.0.1", false},
		{"loopback with junk header", req("127.0.0.1:5555", map[string]string{"X-Forwarded-For": "not an ip"}), "127.0.0.1", false},
		{"proto http", req("127.0.0.1:1", map[string]string{"X-Forwarded-Proto": "http"}), "127.0.0.1", false},
		{"no port", req("192.0.2.1", nil), "192.0.2.1", false},
	}
	for _, c := range cases {
		if got := ClientAddr(c.r); got != c.addr {
			t.Errorf("%s: ClientAddr = %q, want %q", c.name, got, c.addr)
		}
		if got := IsHTTPS(c.r); got != c.https {
			t.Errorf("%s: IsHTTPS = %v, want %v", c.name, got, c.https)
		}
	}
	r := req("203.0.113.9:1", nil)
	r.TLS = &tls.ConnectionState{}
	if !IsHTTPS(r) {
		t.Error("a direct TLS request is HTTPS")
	}
}

func TestClientAddrUsesTheLastLineOfSeveral(t *testing.T) {
	r := req("127.0.0.1:1", nil)
	r.Header.Add("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	r.Header.Add("X-Forwarded-For", "3.3.3.3, 9.9.9.9")
	if got := ClientAddr(r); got != "9.9.9.9" {
		t.Errorf("ClientAddr = %q, want 9.9.9.9", got)
	}
}

func TestBeginReservesAttemptsAtomically(t *testing.T) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	l := NewLimiter(5, time.Minute, c.Now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	granted := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Begin("a") == 0 {
				mu.Lock()
				granted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if granted != 5 {
		t.Errorf("%d attempts reserved while none had finished, want 5", granted)
	}
}

func TestBeginCountsFailuresAndReleasesOnSuccess(t *testing.T) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	l := NewLimiter(5, time.Minute, c.Now)
	for i := 0; i < 4; i++ {
		if l.Begin("a") != 0 {
			t.Fatal("refused too early")
		}
		l.Fail("a")
	}
	// Four failures and one success: the success releases its slot but does
	// not clear the failures.
	if l.Begin("a") != 0 {
		t.Fatal("fifth attempt refused")
	}
	l.Release("a")
	if l.Begin("a") != 0 {
		t.Fatal("a release should free the slot")
	}
	l.Fail("a") // fifth failure
	if wait := l.Begin("a"); wait <= 0 || wait > time.Minute {
		t.Errorf("Begin after five failures = %v", wait)
	}
	c.Advance(61 * time.Second)
	if l.Begin("a") != 0 {
		t.Error("still refused after the minute")
	}
}
