// Package api is Agos's HTTP interface: JSON under /api, the embedded
// interface everywhere else.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/feeds"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/state"
	"getagos.app/agos/internal/unstick"
)

const (
	maxBody        = 1 << 20 // bytes of a JSON request
	defaultAlive   = 20 * time.Second
	defaultDetail  = 5 * time.Second
	loginFailures  = 5
	loginWindow    = time.Minute
	cookieName     = "agos_session"
	contentSecurty = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'"
)

// Deps is what the server needs. Zero Clock, Logger, KeepAlive and
// DetailTimeout take defaults; the rest are required.
type Deps struct {
	Store  *state.Store
	Queue  *queue.Queue
	Client client.Client
	Mover  *mover.Mover
	DB     *db.DB
	Auth   *auth.Service
	Static fs.FS
	Clock  func() time.Time
	Logger *slog.Logger
	// Adder loads torrents into rtorrent. Share the one the follow engine
	// uses; nil builds one from the other fields.
	Adder *adder.Adder
	// Poller checks a feed once when one is added or "Check now" is pressed.
	// Share the one main runs; nil builds one.
	Poller *feeds.Poller
	// Kick asks the follow engine to look again. nil does nothing.
	Kick func()

	// KeepAlive is how often an idle event stream sends a comment line.
	KeepAlive time.Duration
	// Disks gives the last disk readings (see attention.Checker); nil means
	// none are taken.
	Disks DiskSource
	// Packs says which episodes a season pack's files hold, for the cover
	// on an error card; nil means a pack never counts as a cover.
	Packs attention.PackFiles
	// Stuck lists the hash checks left for a person (see unstick.Watcher);
	// nil means none are.
	Stuck StuckSource
	// Location decides where a day begins for Home's "today" and "this week".
	// Zero is the server's local time zone.
	Location *time.Location
	// AttentionEvery is how often an open event stream looks again at what
	// needs the person, for changes no torrent patch announces (a disk
	// filling, rtorrent going quiet).
	AttentionEvery time.Duration
	// DetailTimeout bounds the file, peer and tracker lists, the only
	// handlers that wait on rtorrent.
	DetailTimeout time.Duration
	// ClientAddress is where the client is reached, such as "unix:/run/rtorrent.sock",
	// "tcp:127.0.0.1:5000" or "http://127.0.0.1:8080". Settings shows it read-only,
	// without user info, query or fragment. Empty leaves it out.
	ClientAddress string
	// Base is the path Agos is served under behind a reverse proxy, as
	// NormalizeBase writes it: "" for the root, or "/agos". Every route lives
	// under it, and anything outside it is a 404.
	Base string
}

// DiskSource is where Home reads its disks; *attention.Checker satisfies it.
type DiskSource interface {
	Disks() []attention.Disk
}

// StuckSource is where Home reads the hash checks that stay queued;
// *unstick.Watcher satisfies it. Retry reports whether the hash was one of them.
type StuckSource interface {
	GivenUp() []unstick.Stuck
	Retry(hash string) bool
}

const defaultAttentionEvery = 5 * time.Second

type server struct {
	started int64 // Unix time Agos began
	// attn lists what needs the person now; nil in a bare server built by a
	// test, which then sends no attention events.
	attn      func() []attention.Item
	attnEvery time.Duration
	deps      Deps
	cookie    string // the session cookie's name
	outer     http.Handler
	mux       *http.ServeMux
	limiter   *auth.Limiter
	adder     *adder.Adder
	routes    []string // every pattern registered with handle, for tests
}

// New returns the handler for the whole program.
func New(deps Deps) http.Handler {
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.KeepAlive <= 0 {
		deps.KeepAlive = defaultAlive
	}
	if deps.Location == nil {
		deps.Location = time.Local
	}
	if deps.AttentionEvery <= 0 {
		deps.AttentionEvery = defaultAttentionEvery
	}
	if deps.DetailTimeout <= 0 {
		deps.DetailTimeout = defaultDetail
	}
	if deps.Adder == nil {
		deps.Adder = adder.New(adder.Config{Client: deps.Client, Queue: deps.Queue, DB: deps.DB, Store: deps.Store, Clock: deps.Clock, Logger: deps.Logger})
	}
	if deps.Kick == nil {
		deps.Kick = func() {}
	}
	if deps.Poller == nil {
		deps.Poller = &feeds.Poller{DB: deps.DB, Client: feeds.NewClient(), Now: deps.Clock, Kick: deps.Kick, Log: deps.Logger}
	}
	s := &server{adder: deps.Adder, deps: deps, mux: http.NewServeMux(), limiter: auth.NewLimiter(loginFailures, loginWindow, deps.Clock), cookie: cookieNameFor(deps.Base)}
	s.outer = underBase(deps.Base, http.HandlerFunc(s.serve))
	s.started = deps.Clock().Unix()
	s.attnEvery = deps.AttentionEvery
	s.attn = s.attentionNow

	s.handle("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	s.handle("POST /api/setup", s.setup)
	s.handle("POST /api/login", s.login)
	s.handle("POST /api/logout", s.authed(s.logout))
	s.handle("GET /api/me", s.me)
	s.handle("POST /api/client/retry", s.authed(s.retrySignIn))
	s.handle("GET /api/events", s.authed(s.events))
	s.handle("POST /api/actions", s.authed(s.actions))
	s.handle("POST /api/torrents", s.authed(s.add))
	s.handle("GET /api/home", s.authed(s.home))
	s.handle("GET /api/activity", s.authed(s.activity))
	s.handle("GET /api/settings", s.authed(s.getSettings))
	s.handle("PUT /api/settings", s.authed(s.putSettings))
	s.handle("POST /api/password", s.authed(s.password))
	s.handle("GET /api/saved", s.authed(s.listSaved))
	s.handle("POST /api/saved", s.authed(s.createSaved))
	s.handle("POST /api/saved/parse", s.authed(s.parseSaved))
	s.handle("PUT /api/saved/{id}", s.authed(s.updateSaved))
	s.handle("DELETE /api/saved/{id}", s.authed(s.deleteSaved))
	s.handle("GET /api/feeds", s.authed(s.listFeeds))
	s.handle("POST /api/feeds", s.authed(s.createFeed))
	s.handle("PUT /api/feeds/{id}", s.authed(s.updateFeed))
	s.handle("DELETE /api/feeds/{id}", s.authed(s.deleteFeed))
	s.handle("POST /api/feeds/{id}/check", s.authed(s.checkFeed))
	s.handle("GET /api/feeds/{id}/items", s.authed(s.feedItems))
	s.handle("POST /api/feed-items/{item}/grab", s.authed(s.grabFeedItem))
	s.handle("POST /api/import/rutorrent/read", s.authed(s.needs(capImport, s.readImport)))
	s.handle("POST /api/import/rutorrent", s.authed(s.needs(capImport, s.runImport)))
	s.handle("GET /api/shows", s.authed(s.listShows))
	s.handle("POST /api/shows", s.authed(s.createShow))
	s.handle("POST /api/shows/enabled", s.authed(s.setShowsEnabled))
	s.handle("POST /api/shows/preview", s.authed(s.previewShow))
	s.handle("POST /api/shows/from-name", s.authed(s.showFromName))
	s.handle("GET /api/shows/titles", s.authed(s.showTitles))
	s.handle("GET /api/shows/{id}/grabs", s.authed(s.showGrabs))
	s.handle("PUT /api/shows/{id}", s.authed(s.updateShow))
	s.handle("DELETE /api/shows/{id}", s.authed(s.deleteShow))
	s.handle("DELETE /api/grabs/{id}", s.authed(s.deleteGrab))
	s.handle("POST /api/rules/{id}/run", s.authed(s.runRule))
	s.handle("POST /api/rules/{id}/snooze", s.authed(s.snoozeRule))
	s.handle("GET /api/rules/{id}/shadow", s.authed(s.shadowReport))
	s.handle("GET /api/rates", s.authed(s.rates))
	s.handle("GET /api/limits", s.authed(s.getLimits))
	s.handle("PUT /api/limits", s.authed(s.putLimits))
	s.handle("GET /api/mover", s.authed(s.ifMover(s.getMover)))
	s.handle("PUT /api/mover", s.authed(s.ifMover(s.putMover)))
	s.handle("GET /api/torrents/{hash}/files", s.authed(s.detail(func(c client.Client) detailFunc {
		return func(r *http.Request, hash string) (any, error) { return c.Files(r.Context(), hash) }
	})))
	s.handle("GET /api/torrents/{hash}/peers", s.authed(s.detail(func(c client.Client) detailFunc {
		return func(r *http.Request, hash string) (any, error) { return c.Peers(r.Context(), hash) }
	})))
	s.handle("GET /api/torrents/{hash}/trackers", s.authed(s.detail(func(c client.Client) detailFunc {
		return func(r *http.Request, hash string) (any, error) { return c.Trackers(r.Context(), hash) }
	})))
	s.handle("GET /api/torrents/{hash}/info", s.authed(s.detail(func(c client.Client) detailFunc {
		return func(r *http.Request, hash string) (any, error) { return c.Info(r.Context(), hash) }
	})))
	s.handle("GET /api/torrents/{hash}/file", s.authed(s.needs(capTorrentFile, s.torrentFile)))
	s.handle("PUT /api/torrents/{hash}/files/priority", s.authed(s.setFilePriority))
	s.handle("POST /api/torrents/{hash}/trackers", s.authed(s.addTracker))
	s.handle("PUT /api/torrents/{hash}/trackers/{index}", s.authed(s.needs(capTrackerToggle, s.setTracker)))
	// A path under /api that matches nothing above is a JSON 404, never the
	// interface's index page.
	noEndpoint := func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "There is no such endpoint.")
	}
	s.mux.HandleFunc("/api", noEndpoint)
	s.mux.HandleFunc("/api/", noEndpoint)
	s.mux.Handle("/", staticHandler(deps.Static, deps.Base))
	return s
}

// handle registers a route and remembers its pattern.
func (s *server) handle(pattern string, h http.HandlerFunc) {
	s.routes = append(s.routes, pattern)
	s.mux.HandleFunc(pattern, h)
}

func isAPI(p string) bool { return p == "/api" || strings.HasPrefix(p, "/api/") }

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", contentSecurty)
	s.outer.ServeHTTP(w, r)
}

// serve handles a request whose path is already relative to the base.
func (s *server) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if isAPI(r.URL.Path) {
		h.Set("Cache-Control", "no-store")
		// CSRF defence. A cookie rides along on any request a page on another
		// site makes, but a browser sends a custom header like this one on a
		// cross-site request only after a CORS preflight, which Agos never
		// approves. So a request that changes something must carry it.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Agos") != "1" {
			writeError(w, http.StatusForbidden, "That request is missing its X-Agos header.")
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *server) log() *slog.Logger { return s.deps.Logger }

// authed runs h only for a request with a valid session cookie.
func (s *server) authed(h func(http.ResponseWriter, *http.Request, auth.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.user(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		h(w, r, u)
	}
}

func (s *server) user(r *http.Request) (auth.User, bool) {
	c, err := r.Cookie(s.cookie)
	if err != nil {
		return auth.User{}, false
	}
	return s.deps.Auth.Authenticate(c.Value)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		slog.Error("api: encoding a response", "err", err)
		status, buf = http.StatusInternalServerError, *bytes.NewBufferString(`{"error":"Something went wrong."}` + "\n")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// readJSON decodes the request body into v: at most 1 MiB, no unknown fields,
// nothing after the value. It writes the error reply itself and reports false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = errors.New("trailing data")
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "That request is too large.")
		} else {
			writeError(w, http.StatusBadRequest, "That request couldn't be read.")
		}
		return false
	}
	return true
}
