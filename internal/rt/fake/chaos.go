package fake

import (
	"net"
	"os"
	"time"
)

// Fault injection. Everything here is for tests and for cmd/fakert: it makes
// the fake misbehave the ways a real rtorrent does, so Agos can be shown to
// survive them.

type hook struct {
	after bool
	match func(method string, args []any) bool
	fn    func()
	used  bool
}

type chaos struct {
	dropReply map[string]dropSpec
	slow      time.Duration
	hooks     []*hook
}

type dropSpec struct {
	n    int
	hang bool
}

// DropReply makes the next n calls of method run, and then go unanswered: the
// call has been applied, the client never hears. With hang the connection is
// left open (the client times out); otherwise it is closed, as when rtorrent
// or the link dies after doing the work.
func (s *Server) DropReply(method string, n int, hang bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chaos.dropReply == nil {
		s.chaos.dropReply = map[string]dropSpec{}
	}
	s.chaos.dropReply[method] = dropSpec{n: n, hang: hang}
}

// SlowReplies delays every reply by d (0 turns it off).
func (s *Server) SlowReplies(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chaos.slow = d
}

// OnCall runs fn once, the first time a call matches: before the call is run
// (after false) or after it was run and before its reply is sent (after true).
// fn may call Restart or RefuseFor; a connection it closes gets no reply.
func (s *Server) OnCall(after bool, match func(method string, args []any) bool, fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chaos.hooks = append(s.chaos.hooks, &hook{after: after, match: match, fn: fn})
}

// RestartOnCall restarts the server (Restart) the first time a call matches:
// before it is run, or after it was run (its reply is then lost).
func (s *Server) RestartOnCall(after bool, match func(method string, args []any) bool, keep bool) {
	s.OnCall(after, match, func() { s.Restart(keep) })
}

// Method matches a call by its method name, for OnCall.
func Method(name string) func(string, []any) bool {
	return func(m string, _ []any) bool { return m == name }
}

// Restart ends every connection and starts listening again at once, as an
// rtorrent restart does. With keep the torrents stay as they were (a session
// that was saved); without it they are gone, as when the session was lost. A
// download that was hashing is not any more. The files on disk (FS) stay in
// both cases, and the speed limits are forgotten. Calls in flight get no reply.
func (s *Server) Restart(keep bool) { s.RefuseFor(0, keep) }

// RefuseFor ends every connection and refuses new ones for d (the socket is
// gone, or the port refuses), then listens again. keep is as for Restart.
func (s *Server) RefuseFor(d time.Duration, keep bool) {
	s.mu.Lock()
	if s.closed || s.ln == nil {
		s.mu.Unlock()
		return
	}
	ln, ended := s.ln, s.acceptDone
	s.ln = nil
	for c := range s.conns {
		c.Close()
		delete(s.conns, c)
	}
	// A new process: what was only set while the old one ran is gone.
	s.pid++
	s.downLimit, s.upLimit = 0, 0
	if !keep {
		s.torrents = nil
	} else {
		for i := range s.torrents {
			s.torrents[i].Hashing = false
		}
	}
	s.mu.Unlock()
	ln.Close()
	<-ended
	if d <= 0 {
		s.relisten()
		return
	}
	time.AfterFunc(d, s.relisten)
}

func (s *Server) relisten() {
	if s.network == "unix" {
		os.Remove(s.address)
	}
	ln, err := net.Listen(s.network, s.address)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || s.closed || s.ln != nil {
		if ln != nil {
			ln.Close()
		}
		return
	}
	s.serveOn(ln)
}

// hooksFor returns, and marks used, the hooks that match this call. Callers
// hold s.mu.
func (s *Server) hooksFor(after bool, method string, args []any) []func() {
	var out []func()
	for _, h := range s.chaos.hooks {
		if !h.used && h.after == after && h.match(method, args) {
			h.used = true
			out = append(out, h.fn)
		}
	}
	return out
}

// connLive reports whether c is still one of the server's connections: a
// restart closes them all.
func (s *Server) connLive(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.conns[c]
	return ok
}
