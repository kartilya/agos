// Package fake is a qBittorrent Web API stand-in for tests. It answers
// what the real thing answers for the calls Agos makes: a wrong login is
// HTTP 200 with the body "Fails.", a right one is "Ok." with a SID cookie,
// and a call without a valid session is 403.
package fake

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Torrent mirrors the fields of qBittorrent's torrents/info answer that Agos
// reads. Hashes are kept lower case, as qBittorrent sends them.
type Torrent struct {
	Hash         string  `json:"hash"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	Category     string  `json:"category"`
	Tags         string  `json:"tags"`
	SavePath     string  `json:"save_path"`
	Size         int64   `json:"size"`
	Progress     float64 `json:"progress"`
	Dlspeed      int64   `json:"dlspeed"`
	Upspeed      int64   `json:"upspeed"`
	Downloaded   int64   `json:"downloaded"`
	Completed    int64   `json:"completed"`
	Uploaded     int64   `json:"uploaded"`
	Ratio        float64 `json:"ratio"`
	NumSeeds     int     `json:"num_seeds"`
	NumLeechs    int     `json:"num_leechs"`
	AddedOn      int64   `json:"added_on"`
	CompletionOn int64   `json:"completion_on"`
	Tracker      string  `json:"tracker"`
}

// Call is one request the server saw. Path is the full request path,
// including any base path the client was given.
type Call struct {
	Path string
	Form url.Values
}

// Server is a fake qBittorrent Web UI.
type Server struct {
	ts      *httptest.Server
	version string

	mu        sync.Mutex
	user      string
	password  string
	authOn    bool
	sessions  map[string]bool
	logins    int
	slow      time.Duration
	drops     map[string]int
	loginBody string
	calls     []Call
	torrents  map[string]Torrent
}

// New starts a server that reports apiVersion ("2.8.3", "2.11.2") as its Web
// API version. Until SetLogin is called it asks for no login.
func New(apiVersion string) *Server {
	s := &Server{
		version:  apiVersion,
		sessions: map[string]bool{},
		drops:    map[string]int{},
		torrents: map[string]Torrent{},
	}
	s.ts = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// URL is the server's base address.
func (s *Server) URL() string { return s.ts.URL }

// Close stops the server.
func (s *Server) Close() { s.ts.Close() }

// SetLogin makes the server ask for this user and password.
func (s *Server) SetLogin(user, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.user, s.password, s.authOn = user, password, true
}

// Logins is how many login attempts the server has seen, right or wrong.
func (s *Server) Logins() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins
}

// ExpireSession ends every session: calls answer 403 until a new login.
func (s *Server) ExpireSession() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = map[string]bool{}
}

// SetLoginBody makes every login answer 200 with this body, as a proxy's page
// would.
func (s *Server) SetLoginBody(b string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loginBody = b
}

// Slow makes every answer wait d first.
func (s *Server) Slow(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slow = d
}

// DropNext closes the connection, with no answer, on the next n requests
// whose path ends with path (for example "app/webapiVersion").
func (s *Server) DropNext(path string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drops[path] = n
}

// Calls is every request seen so far, oldest first.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// Add puts a torrent on the server.
func (s *Server) Add(t Torrent) {
	t.Hash = strings.ToLower(t.Hash)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.torrents[t.Hash] = t
}

// Torrent returns the torrent with this hash, in either case.
func (s *Server) Torrent(hash string) (Torrent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.torrents[strings.ToLower(hash)]
	return t, ok
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	form := r.Form
	api := r.URL.Path
	if i := strings.Index(api, "/api/v2/"); i >= 0 {
		api = api[i+len("/api/v2/"):]
	}

	s.mu.Lock()
	s.calls = append(s.calls, Call{Path: r.URL.Path, Form: form})
	slow := s.slow
	drop := false
	for p, n := range s.drops {
		if n > 0 && strings.HasSuffix(r.URL.Path, p) {
			s.drops[p] = n - 1
			drop = true
			break
		}
	}
	s.mu.Unlock()

	if slow > 0 {
		select {
		case <-time.After(slow):
		case <-r.Context().Done():
			return
		}
	}
	if drop {
		if hj, ok := w.(http.Hijacker); ok {
			if c, _, err := hj.Hijack(); err == nil {
				c.Close()
			}
		}
		return
	}
	// qBittorrent answers 401 when the Referer is missing or names another host.
	if ref := r.Header.Get("Referer"); ref == "" || !strings.Contains(ref, r.Host) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if api == "auth/login" {
		s.login(w, form)
		return
	}
	if !s.authorised(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	switch api {
	case "app/webapiVersion":
		_, _ = w.Write([]byte(s.version))
	case "torrents/info":
		s.info(w, form)
	default:
		http.NotFound(w, r)
	}
}

// info answers torrents/info: every torrent, or only those named in hashes
// (lower case, joined with "|"), sorted by hash so answers are stable.
func (s *Server) info(w http.ResponseWriter, form url.Values) {
	var want map[string]bool
	if h := form.Get("hashes"); h != "" {
		want = map[string]bool{}
		for _, x := range strings.Split(h, "|") {
			want[strings.ToLower(x)] = true
		}
	}
	s.mu.Lock()
	out := make([]Torrent, 0, len(s.torrents))
	for h, t := range s.torrents {
		if want == nil || want[h] {
			out = append(out, t)
		}
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Hash < out[j].Hash })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) login(w http.ResponseWriter, form url.Values) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logins++
	if s.loginBody != "" {
		_, _ = w.Write([]byte(s.loginBody))
		return
	}
	if s.authOn && (form.Get("username") != s.user || form.Get("password") != s.password) {
		_, _ = w.Write([]byte("Fails."))
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	sid := hex.EncodeToString(b)
	s.sessions[sid] = true
	http.SetCookie(w, &http.Cookie{Name: "SID", Value: sid, Path: "/", HttpOnly: true})
	_, _ = w.Write([]byte("Ok."))
}

func (s *Server) authorised(r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.authOn {
		return true
	}
	c, err := r.Cookie("SID")
	return err == nil && s.sessions[c.Value]
}
