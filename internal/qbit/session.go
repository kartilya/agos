// Package qbit drives qBittorrent through its Web API v2: a cookie session
// from auth/login, and form requests under /api/v2/.
package qbit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
)

// Config says where qBittorrent is and how to sign in.
type Config struct {
	BaseURL  string // "http://host:8080" or with a path
	User     string // "" means no login
	Password string
	Timeout  time.Duration
	Logger   *slog.Logger
}

// The oldest Web API Agos speaks, and the first with torrent export.
var (
	minAPI         = [3]int{2, 8, 3}
	torrentFileAPI = [3]int{2, 8, 11}
)

const maxBody = 64 << 20

// Client is a qBittorrent session.
type Client struct {
	base     string
	user     string
	password string
	log      *slog.Logger
	http     *http.Client

	loginMu sync.Mutex // one login at a time
	mu      sync.Mutex // guards what follows
	gen     int        // bumped by every successful login
	refused bool
	version [3]int
	// versionStale is true until the Web API version has been read on the
	// current session: at New, and again after every successful sign-in.
	versionStale bool
	verMu        sync.Mutex // one version read at a time; never held with loginMu
	// attempts counts the sign-in requests sent; lastLogin is how the latest
	// one ended. A caller that waited for loginMu while another attempt ran
	// takes that answer instead of sending a request of its own.
	attempts  int
	lastLogin error
}

// New checks the URL and makes a client. It does not touch the network.
func New(c Config) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(c.BaseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("qbittorrent: the address must look like http://host:8080")
	}
	u.RawQuery, u.Fragment = "", ""
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	log := c.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	jar, _ := cookiejar.New(nil)
	return &Client{
		base:     strings.TrimRight(u.String(), "/"),
		user:     c.User,
		password: c.Password,
		log:      log,
		http:     &http.Client{Timeout: timeout, Jar: jar},

		versionStale: true,
	}, nil
}

func (c *Client) Kind() client.Kind { return client.KindQbittorrent }
func (c *Client) Name() string      { return "qBittorrent" }

// Capabilities lists the optional features qBittorrent has.
func (c *Client) Capabilities() client.Capabilities {
	c.mu.Lock()
	defer c.mu.Unlock()
	return client.Capabilities{TorrentFile: !older(c.version, torrentFileAPI), Comment: true}
}

// CheckLabel refuses a category qBittorrent can't be given.
func (c *Client) CheckLabel(label string) error {
	if label == "" {
		return fmt.Errorf("%w: a category can't be empty", client.ErrBadLabel)
	}
	for _, r := range label {
		if r == '\\' || r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: %q contains %q", client.ErrBadLabel, label, r)
		}
	}
	return nil
}

// APIVersion is the Web API version read by Connect.
func (c *Client) APIVersion() (major, minor, patch int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version[0], c.version[1], c.version[2]
}

// Connect signs in (if there is a user) and reads the Web API version. After
// a refused sign-in it answers ErrSignInRefused without any request; only
// RetrySignIn tries again.
func (c *Client) Connect(ctx context.Context) error {
	if c.isRefused() {
		return signInRefused()
	}
	if c.user != "" {
		if err := c.login(ctx); err != nil {
			return err
		}
	}
	return c.learnVersion(ctx)
}

// ErrTooOld is wrapped by the error for a qBittorrent whose Web API is older
// than Agos speaks.
var ErrTooOld = errors.New("qbittorrent: Web API too old")

// tooOldError names the version found and the one needed. It is also
// ErrUnavailable, so whatever retries on that (the queue, a follow's grab)
// waits instead of failing for good.
type tooOldError struct{ found [3]int }

func (e *tooOldError) Error() string {
	return fmt.Sprintf("qbittorrent: Web API %s is too old; Agos needs %s or newer", fmtVersion(e.found), fmtVersion(minAPI))
}
func (e *tooOldError) UserText() string { return e.Error() }
func (e *tooOldError) Is(target error) bool {
	return target == ErrTooOld || target == client.ErrUnavailable
}

// learnVersion reads the Web API version and checks it is new enough. It sends
// no sign-in of its own. A good read marks the version fresh for the session it
// was read on, unless a new sign-in came meanwhile.
func (c *Client) learnVersion(ctx context.Context) error {
	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()
	body, err := c.get(ctx, "app/webapiVersion", nil)
	if err != nil {
		return err
	}
	v, err := parseVersion(string(body))
	if err != nil {
		return fmt.Errorf("qbittorrent: unreadable Web API version %q; is this a qBittorrent Web UI?", short(string(body)))
	}
	if older(v, minAPI) {
		return &tooOldError{found: v}
	}
	c.mu.Lock()
	c.version = v
	if c.gen == gen {
		c.versionStale = false
	}
	c.mu.Unlock()
	return nil
}

// ensureVersion reads the version if it has not been read on this session. It
// holds no login lock, and a caller that finds another read under way goes on
// without waiting for it. Only a too-old answer is an error here: any other
// failure leaves the version stale for the next call, and the call that asked
// goes on to meet the same trouble itself.
func (c *Client) ensureVersion(ctx context.Context) error {
	if !c.isStale() || !c.verMu.TryLock() {
		return nil
	}
	defer c.verMu.Unlock()
	if !c.isStale() {
		return nil
	}
	if err := c.learnVersion(ctx); errors.Is(err, ErrTooOld) {
		return err
	}
	return nil
}

func (c *Client) isStale() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.versionStale
}

// RetrySignIn makes one sign-in attempt, and clears the refused state if it
// works. Retries made at the same time, or while a call's own sign-in is on
// the wire, share that one request. When it works the Web API version is read
// (with no second sign-in), so what the client can do is known again.
func (c *Client) RetrySignIn(ctx context.Context) error {
	if c.user == "" {
		// Nothing to sign in with: ask once more whether qBittorrent now lets
		// requests through.
		c.setRefused(false)
		return c.learnVersion(ctx)
	}
	if err := c.login(ctx); err != nil {
		return err
	}
	return c.learnVersion(ctx)
}

// signInRefused is the error for a refused sign-in. It is also ErrUnavailable,
// so whatever retries on that later (the queue, a follow's grab) waits and
// asks again; the client answers from its refused state without a request.
func signInRefused() error {
	return fmt.Errorf("%w: %w: qBittorrent did not accept the user name and password", client.ErrSignInRefused, client.ErrUnavailable)
}

func (c *Client) isRefused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refused
}

func (c *Client) setRefused(v bool) {
	c.mu.Lock()
	c.refused = v
	c.mu.Unlock()
}

// login makes one attempt, for Connect and RetrySignIn, unless another attempt
// ended while this caller waited its turn; then it gives that attempt's answer.
func (c *Client) login(ctx context.Context) error {
	c.mu.Lock()
	seen := c.attempts
	c.mu.Unlock()
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	c.mu.Lock()
	moved, last := c.attempts != seen, c.lastLogin
	c.mu.Unlock()
	if moved {
		return last
	}
	return c.doLogin(ctx)
}

// relogin signs in again for a call that saw the session end at generation
// gen. It never sends a login once the client is refused, and sends none if
// another call has signed in since gen.
func (c *Client) relogin(ctx context.Context, gen int) error {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	c.mu.Lock()
	refused, moved := c.refused, c.gen != gen
	c.mu.Unlock()
	if refused {
		return signInRefused()
	}
	if moved {
		return nil
	}
	return c.doLogin(ctx)
}

// doLogin makes one attempt; loginMu must be held. A refusal sets the refused
// state; a success clears it. The password goes only in the POST body.
func (c *Client) doLogin(ctx context.Context) error {
	err := c.attemptLogin(ctx)
	c.mu.Lock()
	c.attempts++
	c.lastLogin = err
	c.mu.Unlock()
	return err
}

func (c *Client) attemptLogin(ctx context.Context) error {
	status, body, err := c.send(ctx, http.MethodPost, "auth/login",
		url.Values{"username": {c.user}, "password": {c.password}})
	if err != nil {
		return err
	}
	text := strings.TrimSpace(string(body))
	switch {
	case (status == http.StatusOK && text == "Ok.") || (status == http.StatusNoContent && text == ""):
		// 4.6.7 answers 200 "Ok."; 5.3.1 answers 204 with no body.
		c.mu.Lock()
		c.refused = false
		c.versionStale = true
		c.gen++
		c.mu.Unlock()
		return nil
	case (status == http.StatusOK && text == "Fails.") || status == http.StatusUnauthorized || status == http.StatusForbidden:
		// A wrong login is 200 "Fails." on 4.6.7 and 401 on 5.3.1; 403 is
		// qBittorrent banning this address.
		c.log.Warn("qbittorrent sign-in refused", "user", c.user, "status", status)
		c.setRefused(true)
		return signInRefused()
	case status == http.StatusOK:
		return fmt.Errorf("%w: qBittorrent's sign-in answered something unexpected; is a proxy in the way?", client.ErrUnavailable)
	default:
		return statusError(status, "auth/login")
	}
}

func (c *Client) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return c.call(ctx, http.MethodGet, path, nil)
}

func (c *Client) post(ctx context.Context, path string, form url.Values) ([]byte, error) {
	if form == nil {
		form = url.Values{}
	}
	return c.call(ctx, http.MethodPost, path, form)
}

// call sends a request. A 403 means the session ended: it signs in once and
// repeats the call once. If that sign-in is refused, the client stays refused.
// A 403 after a sign-in that worked is not a refusal: qBittorrent will not do
// this call, and the answer is ErrUnavailable.
func (c *Client) call(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	if form == nil {
		return c.callBody(ctx, method, path, "", nil)
	}
	return c.callBody(ctx, method, path, "application/x-www-form-urlencoded", []byte(form.Encode()))
}

// callBody is call with a body already built, such as a multipart upload.
func (c *Client) callBody(ctx context.Context, method, path, ctype string, payload []byte) ([]byte, error) {
	if c.isRefused() {
		return nil, signInRefused()
	}
	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()
	status, body, err := c.sendBody(ctx, method, path, ctype, payload)
	if err != nil {
		return nil, err
	}
	if status == http.StatusForbidden {
		if c.user == "" {
			c.setRefused(true)
			return nil, fmt.Errorf("%w: %w: qBittorrent asks for a user name and password", client.ErrSignInRefused, client.ErrUnavailable)
		}
		if err := c.relogin(ctx, gen); err != nil {
			return nil, err
		}
		if status, body, err = c.sendBody(ctx, method, path, ctype, payload); err != nil {
			return nil, err
		}
		if status == http.StatusForbidden {
			return nil, fmt.Errorf("%w: qBittorrent answered 403 to %s after a good sign-in", client.ErrUnavailable, strings.SplitN(path, "?", 2)[0])
		}
	}
	if status < 200 || status > 299 { // 5.3.1 answers some actions 204
		return nil, statusError(status, path)
	}
	return body, nil
}

// send makes one request and maps a transport failure or a 5xx to
// ErrUnavailable. Any other status is the caller's to read.
func (c *Client) send(ctx context.Context, method, path string, form url.Values) (int, []byte, error) {
	if form == nil {
		return c.sendBody(ctx, method, path, "", nil)
	}
	return c.sendBody(ctx, method, path, "application/x-www-form-urlencoded", []byte(form.Encode()))
}

func (c *Client) sendBody(ctx context.Context, method, path, ctype string, payload []byte) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v2/"+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Referer", c.base)
	if payload != nil {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			if errors.Is(cerr, context.DeadlineExceeded) {
				return 0, nil, fmt.Errorf("%w: %w", client.ErrUnavailable, cerr)
			}
			return 0, nil, cerr
		}
		return 0, nil, fmt.Errorf("%w: qBittorrent did not answer (%s)", client.ErrUnavailable, reason(err))
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: qBittorrent's answer was cut off (%s)", client.ErrUnavailable, reason(err))
	}
	if resp.StatusCode >= 500 {
		return 0, nil, fmt.Errorf("%w: qBittorrent answered %d", client.ErrUnavailable, resp.StatusCode)
	}
	return resp.StatusCode, b, nil
}

// reason is an error's text without the request URL.
func reason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}

// httpError is an answer with a status Agos did not expect. The status is kept
// for callers that treat one code as meaningful (409 on createCategory).
type httpError struct {
	status int
	err    error
}

func (e *httpError) Error() string { return e.err.Error() }
func (e *httpError) Unwrap() error { return e.err }

// httpStatus is the status behind err, or 0 if err is not an httpError.
func httpStatus(err error) int {
	var h *httpError
	if errors.As(err, &h) {
		return h.status
	}
	return 0
}

func statusError(status int, path string) error {
	p := path
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if status == http.StatusNotFound && (strings.HasPrefix(p, "torrents/") || p == "sync/torrentPeers") {
		return &httpError{status, fmt.Errorf("%w: qBittorrent has no such torrent", client.ErrNotFound)}
	}
	return &httpError{status, fmt.Errorf("qbittorrent: %s answered %d", p, status)}
}

func parseVersion(s string) ([3]int, error) {
	var v [3]int
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) < 2 || len(parts) > 3 {
		return v, errors.New("not a version")
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, errors.New("not a version")
		}
		v[i] = n
	}
	return v, nil
}

func older(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func fmtVersion(v [3]int) string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

// short cuts a server's text to what fits in an error.
func short(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "..."
	}
	return s
}
