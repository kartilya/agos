// Package fake is a qBittorrent Web API stand-in for tests. It answers
// what the real thing answers for the calls Agos makes: a wrong login is
// HTTP 200 with the body "Fails.", a right one is "Ok." with a SID cookie,
// and a call without a valid session is 403.
package fake

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/torrentfile"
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
	Path  string
	Form  url.Values
	Files map[string][]byte // uploaded parts of a multipart request, by field name
}

// File is one entry of torrents/files.
type File struct {
	Index    int     `json:"index"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	Progress float64 `json:"progress"`
	Priority int     `json:"priority"`
}

// Peer is one entry of sync/torrentPeers.
type Peer struct {
	Client   string  `json:"client"`
	DlSpeed  int64   `json:"dl_speed"`
	UpSpeed  int64   `json:"up_speed"`
	Progress float64 `json:"progress"`
	Flags    string  `json:"flags"`
}

// Tracker is one entry of torrents/trackers.
type Tracker struct {
	URL       string `json:"url"`
	Status    int    `json:"status"`
	NumPeers  int    `json:"num_peers"`
	NumSeeds  int    `json:"num_seeds"`
	NumLeechs int    `json:"num_leeches"`
	Msg       string `json:"msg"`
}

// Server is a fake qBittorrent Web UI.
type Server struct {
	ts      *httptest.Server
	version string

	mu          sync.Mutex
	user        string
	password    string
	authOn      bool
	sessions    map[string]bool
	logins      int
	slow        time.Duration
	drops       map[string]int
	loginBody   string
	modernLogin bool
	calls       []Call
	torrents    map[string]Torrent

	categories  map[string]bool
	files       map[string][]File
	peers       map[string]map[string]Peer
	trackers    map[string][]Tracker
	props       map[string]map[string]any
	exports     map[string][]byte
	fails       map[string]int
	prefs       map[string]any
	strictVerbs bool
	downLimit   int64
	upLimit     int64
}

// New starts a server that reports apiVersion ("2.8.3", "2.11.2") as its Web
// API version. Until SetLogin is called it asks for no login.
func New(apiVersion string) *Server {
	s := &Server{
		version:  apiVersion,
		sessions: map[string]bool{},
		drops:    map[string]int{},
		torrents: map[string]Torrent{},

		categories: map[string]bool{},
		files:      map[string][]File{},
		peers:      map[string]map[string]Peer{},
		trackers:   map[string][]Tracker{},
		props:      map[string]map[string]any{},
		exports:    map[string][]byte{},
		fails:      map[string]int{},
	}
	s.ts = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// URL is the server's base address.
func (s *Server) URL() string { return s.ts.URL }

// Close stops the server.
func (s *Server) Close() { s.ts.Close() }

// StrictVerbs makes the server answer 404 to the stop and start verbs its
// version does not have: pause and resume from 2.11, stop and start before.
// Off by default, when it accepts both on every version.
func (s *Server) StrictVerbs(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.strictVerbs = on
}

// SetVersion changes the Web API version the server reports, as an upgrade
// of qBittorrent does.
func (s *Server) SetVersion(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = v
}

func (s *Server) apiVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// wrongVerb says whether api is a stop or start verb this version lacks.
func (s *Server) wrongVerb(api string) bool {
	s.mu.Lock()
	strict := s.strictVerbs
	s.mu.Unlock()
	if !strict {
		return false
	}
	var major, minor int
	_, _ = fmt.Sscanf(s.apiVersion(), "%d.%d", &major, &minor)
	modern := major > 2 || (major == 2 && minor >= 11)
	switch api {
	case "torrents/pause", "torrents/resume":
		return modern
	case "torrents/stop", "torrents/start":
		return !modern
	}
	return false
}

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

// SetModernLogin makes the server answer as qBittorrent 5.3.1 (Web API 2.16.2)
// does where 4.6.7 does not: 204 with no body for a right login and 401 for a
// wrong one (4.6.7: 200 "Ok." and 200 "Fails."), and 204 from
// torrents/addTrackers (4.6.7: 200).
func (s *Server) SetModernLogin(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modernLogin = on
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

// Torrents is every torrent the server holds, sorted by hash.
func (s *Server) Torrents() []Torrent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Torrent, 0, len(s.torrents))
	for _, t := range s.torrents {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hash < out[j].Hash })
	return out
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	var files map[string][]byte
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		_ = r.ParseMultipartForm(64 << 20)
		files = map[string][]byte{}
		if r.MultipartForm != nil {
			for name, hs := range r.MultipartForm.File {
				for _, h := range hs {
					if f, err := h.Open(); err == nil {
						b, _ := io.ReadAll(f)
						f.Close()
						files[name] = b
					}
				}
			}
		}
	} else {
		_ = r.ParseForm()
	}
	form := r.Form
	api := r.URL.Path
	if i := strings.Index(api, "/api/v2/"); i >= 0 {
		api = api[i+len("/api/v2/"):]
	}

	s.mu.Lock()
	s.calls = append(s.calls, Call{Path: r.URL.Path, Form: form, Files: files})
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
	s.mu.Lock()
	failStatus := s.fails[api]
	s.mu.Unlock()
	if failStatus != 0 {
		http.Error(w, "failed on request", failStatus)
		return
	}
	if s.wrongVerb(api) {
		http.NotFound(w, r)
		return
	}
	switch api {
	case "app/webapiVersion":
		_, _ = w.Write([]byte(s.apiVersion()))
	case "torrents/info":
		s.info(w, form)
	default:
		if !s.action(w, api, form, files) {
			http.NotFound(w, r)
		}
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
		if s.modernLogin {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("Fails."))
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	sid := hex.EncodeToString(b)
	s.sessions[sid] = true
	http.SetCookie(w, &http.Cookie{Name: "SID", Value: sid, Path: "/", HttpOnly: true})
	if s.modernLogin {
		w.WriteHeader(http.StatusNoContent)
		return
	}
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

// Fail makes every request to this API path (for example "torrents/addTags")
// answer with status.
func (s *Server) Fail(path string, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails[path] = status
}

// SetFiles, SetPeers, SetTrackers, SetProperties and SetExport fill what the
// detail calls answer for a torrent.
func (s *Server) SetFiles(hash string, f []File) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[strings.ToLower(hash)] = f
}

// SetPeers sets the peers, keyed "address:port".
func (s *Server) SetPeers(hash string, p map[string]Peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peers[strings.ToLower(hash)] = p
}

// SetTrackers sets the rows of torrents/trackers, DHT rows included.
func (s *Server) SetTrackers(hash string, t []Tracker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trackers[strings.ToLower(hash)] = t
}

// SetProperties sets the JSON object torrents/properties answers.
func (s *Server) SetProperties(hash string, p map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.props[strings.ToLower(hash)] = p
}

// SetExport sets the .torrent bytes torrents/export answers.
func (s *Server) SetExport(hash string, b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exports[strings.ToLower(hash)] = b
}

// SetLimits sets the global limits, in bytes a second.
func (s *Server) SetLimits(down, up int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.downLimit, s.upLimit = down, up
}

// Limits is the global limits, in bytes a second.
func (s *Server) Limits() (down, up int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downLimit, s.upLimit
}

// Files is the torrent's files as the server holds them now.
func (s *Server) Files(hash string) []File {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]File(nil), s.files[strings.ToLower(hash)]...)
}

// Trackers is the torrent's tracker rows as the server holds them now.
func (s *Server) Trackers(hash string) []Tracker {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Tracker(nil), s.trackers[strings.ToLower(hash)]...)
}

// Category reports whether the category exists.
func (s *Server) Category(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.categories[name]
}

func hashesOf(form url.Values) []string {
	var out []string
	for _, h := range strings.Split(form.Get("hashes"), "|") {
		if h != "" {
			out = append(out, strings.ToLower(h))
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// action serves everything but the version and the list. It reports false for
// a path it does not know.
func (s *Server) action(w http.ResponseWriter, api string, form url.Values, files map[string][]byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	hash := strings.ToLower(form.Get("hash"))
	_, known := s.torrents[hash]
	state := func(st string) {
		for _, h := range hashesOf(form) {
			if t, ok := s.torrents[h]; ok {
				t.State = st
				s.torrents[h] = t
			}
		}
	}
	switch api {
	case "torrents/stop", "torrents/pause":
		state("stoppedDL")
	case "torrents/start", "torrents/resume":
		state("downloading")
	case "torrents/recheck":
		state("checkingDL")
	case "torrents/reannounce":
	case "torrents/delete":
		for _, h := range hashesOf(form) {
			delete(s.torrents, h)
		}
	case "torrents/createCategory":
		name := form.Get("category")
		if name == "" {
			http.Error(w, "Bad Request", http.StatusBadRequest)
		} else if s.categories[name] {
			http.Error(w, "Conflict", http.StatusConflict)
		} else {
			s.categories[name] = true
		}
	case "torrents/setCategory":
		name := form.Get("category")
		if name != "" && !s.categories[name] {
			http.Error(w, "Conflict", http.StatusConflict)
			return true
		}
		for _, h := range hashesOf(form) {
			if t, ok := s.torrents[h]; ok {
				t.Category = name
				s.torrents[h] = t
			}
		}
	case "torrents/addTags":
		for _, h := range hashesOf(form) {
			if t, ok := s.torrents[h]; ok {
				if t.Tags != "" {
					t.Tags += ", "
				}
				t.Tags += form.Get("tags")
				s.torrents[h] = t
			}
		}
	case "torrents/files":
		if !known {
			http.Error(w, "Not Found", http.StatusNotFound)
			return true
		}
		writeJSON(w, append([]File{}, s.files[hash]...))
	case "torrents/filePrio":
		if !known {
			http.Error(w, "Not Found", http.StatusNotFound)
			return true
		}
		prio, _ := strconv.Atoi(form.Get("priority"))
		fs := s.files[hash]
		for _, id := range strings.Split(form.Get("id"), "|") {
			if i, err := strconv.Atoi(id); err == nil && i >= 0 && i < len(fs) {
				fs[i].Priority = prio
			}
		}
	case "sync/torrentPeers":
		if !known {
			http.Error(w, "Not Found", http.StatusNotFound)
			return true
		}
		writeJSON(w, map[string]any{"full_update": true, "rid": 1, "peers": s.peers[hash]})
	case "torrents/trackers":
		if !known {
			http.Error(w, "Not Found", http.StatusNotFound)
			return true
		}
		writeJSON(w, append([]Tracker{}, s.trackers[hash]...))
	case "torrents/addTrackers":
		if !known {
			http.Error(w, "Not Found", http.StatusNotFound)
			return true
		}
		for _, u := range strings.Split(form.Get("urls"), "\n") {
			if u != "" {
				s.trackers[hash] = append(s.trackers[hash], Tracker{URL: u, Status: 2})
			}
		}
		if s.modernLogin {
			w.WriteHeader(http.StatusNoContent)
		}
	case "torrents/properties":
		if !known {
			http.Error(w, "Not Found", http.StatusNotFound)
			return true
		}
		writeJSON(w, s.props[hash])
	case "torrents/export":
		b, ok := s.exports[hash]
		if !known {
			http.Error(w, "Not Found", http.StatusNotFound)
		} else if !ok {
			http.Error(w, "Conflict", http.StatusConflict)
		} else {
			_, _ = w.Write(b)
		}
	case "app/preferences":
		if s.prefs == nil {
			return false
		}
		writeJSON(w, s.prefs)
	case "transfer/downloadLimit":
		_, _ = w.Write([]byte(strconv.FormatInt(s.downLimit, 10)))
	case "transfer/uploadLimit":
		_, _ = w.Write([]byte(strconv.FormatInt(s.upLimit, 10)))
	case "transfer/setDownloadLimit":
		s.downLimit, _ = strconv.ParseInt(form.Get("limit"), 10, 64)
	case "transfer/setUploadLimit":
		s.upLimit, _ = strconv.ParseInt(form.Get("limit"), 10, 64)
	case "torrents/add":
		s.add(w, form, files)
	default:
		return false
	}
	return true
}

// add makes a torrent for each magnet link, and one for an uploaded file. A
// file's hash is the SHA-1 of its bytes, which is not what a real client
// computes but is stable. When the file is a torrent, its hash is the
// info-hash, so a caller that knows the torrent finds it under that hash.
func (s *Server) add(w http.ResponseWriter, form url.Values, files map[string][]byte) {
	var made []Torrent
	for _, u := range strings.Split(form.Get("urls"), "\n") {
		if i := strings.Index(strings.ToLower(u), "btih:"); i >= 0 {
			h := u[i+5:]
			if j := strings.IndexByte(h, '&'); j >= 0 {
				h = h[:j]
			}
			made = append(made, Torrent{Hash: strings.ToLower(h), Name: strings.ToLower(h)})
		}
	}
	if b, ok := files["torrents"]; ok {
		sum := sha1.Sum(b)
		h, name := hex.EncodeToString(sum[:]), ""
		if ih, n, err := torrentfile.InfoHash(b); err == nil {
			h, name = strings.ToLower(ih), n
		}
		if name == "" {
			name = h
		}
		made = append(made, Torrent{Hash: h, Name: name})
	}
	if len(made) == 0 {
		_, _ = w.Write([]byte("Fails."))
		return
	}
	for _, t := range made {
		t.State = "downloading"
		if form.Get("paused") == "true" || form.Get("stopped") == "true" {
			t.State = "pausedDL"
		}
		t.Category = form.Get("category")
		s.torrents[t.Hash] = t
	}
	_, _ = w.Write([]byte("Ok."))
}

// SetPreferences sets what app/preferences answers. Until it is called the
// path answers 404.
func (s *Server) SetPreferences(p map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prefs = p
}
