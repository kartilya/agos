package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Limiter counts failures per key and blocks a key that fails too often. It
// is in memory only, and forgets old entries.
type Limiter struct {
	max    int
	window time.Duration
	now    func() time.Time

	mu        sync.Mutex
	entries   map[string]*entry
	lastSweep time.Time
}

type entry struct {
	fails    []time.Time // failures within the window
	until    time.Time   // blocked until then
	inflight int         // attempts reserved by Begin and not yet finished
}

// NewLimiter blocks a key for window after max failures within window.
func NewLimiter(max int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{max: max, window: window, now: now, entries: map[string]*entry{}, lastSweep: now()}
}

// Blocked returns how long the key must wait; zero means it may try.
func (l *Limiter) Blocked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.entries[key]; ok {
		if wait := e.until.Sub(l.now()); wait > 0 {
			return wait
		}
	}
	return 0
}

// Begin reserves one attempt for the key, and returns zero. It refuses, with
// how long to wait, when the key is blocked or when the attempts still in
// flight plus its recent failures already reach the limit. Reserving before
// the password is checked is what stops a burst of parallel requests from all
// being checked before the first failure is counted. Every Begin that returns
// zero must be ended with Fail or Release.
func (l *Limiter) Begin(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	e := l.entries[key]
	if e == nil {
		e = &entry{}
		l.entries[key] = e
	}
	if wait := e.until.Sub(now); wait > 0 {
		return wait
	}
	e.fails = l.recent(e.fails, now)
	if len(e.fails)+e.inflight >= l.max {
		if len(e.fails) > 0 {
			return l.window - now.Sub(e.fails[0])
		}
		return time.Second // only attempts in flight: they will settle shortly
	}
	e.inflight++
	return 0
}

// Release ends an attempt that did not fail. A success does not clear the
// window's failures.
func (l *Limiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.entries[key]; e != nil && e.inflight > 0 {
		e.inflight--
	}
}

// Fail records a failed attempt, ending the one Begin reserved.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	e := l.entries[key]
	if e == nil {
		e = &entry{}
		l.entries[key] = e
	}
	if e.inflight > 0 {
		e.inflight--
	}
	e.fails = append(l.recent(e.fails, now), now)
	if len(e.fails) >= l.max {
		e.until = now.Add(l.window)
		e.fails = nil
	}
}

func (l *Limiter) recent(fails []time.Time, now time.Time) []time.Time {
	keep := fails[:0]
	for _, f := range fails {
		if now.Sub(f) < l.window {
			keep = append(keep, f)
		}
	}
	return keep
}

// sweep drops entries with nothing left to remember, at most once a window.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	l.lastSweep = now
	for k, e := range l.entries {
		if e.until.After(now) || e.inflight > 0 {
			continue
		}
		if e.fails = l.recent(e.fails, now); len(e.fails) == 0 {
			delete(l.entries, k)
		}
	}
}

func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

// fromLoopbackPeer reports whether the direct peer is this machine, which is
// where a reverse proxy in front of Agos runs. Only then are the X-Forwarded
// headers believed: any other peer could have written them.
func fromLoopbackPeer(r *http.Request) (host string, loopback bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i] // an IPv6 zone
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return host, false
	}
	return ip.String(), ip.IsLoopback()
}

// ClientAddr is the address a request came from, for rate limiting. Behind a
// proxy on this machine it is the last X-Forwarded-For entry: the one the
// proxy appended. Earlier entries are whatever the client sent, so they are
// never used. An empty header, or a last entry that is not an IP, gives the
// peer's own address.
func ClientAddr(r *http.Request) string {
	host, loopback := fromLoopbackPeer(r)
	if loopback {
		if lines := r.Header.Values("X-Forwarded-For"); len(lines) > 0 {
			last := lines[len(lines)-1]
			last = last[strings.LastIndexByte(last, ',')+1:]
			if ip := net.ParseIP(strings.TrimSpace(last)); ip != nil {
				return ip.String()
			}
		}
	}
	return host
}

// IsHTTPS reports whether the browser reached Agos over HTTPS, directly or
// through a proxy on this machine that says so in X-Forwarded-Proto.
func IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if _, loopback := fromLoopbackPeer(r); loopback {
		first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
		return strings.EqualFold(strings.TrimSpace(first), "https")
	}
	return false
}
