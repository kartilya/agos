package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/db"
	qfake "getagos.app/agos/internal/qbit/fake"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/state"
)

func noEnv(string) string { return "" }

func TestParseConfig(t *testing.T) {
	cases := []struct {
		arg, network, address string
	}{
		{"unix:/x/s.sock", "unix", "/x/s.sock"},
		{"tcp:127.0.0.1:5000", "tcp", "127.0.0.1:5000"},
	}
	for _, c := range cases {
		cfg, err := parseConfig([]string{"--rtorrent", c.arg}, noEnv)
		if err != nil {
			t.Fatalf("%s: %v", c.arg, err)
		}
		if cfg.Network != c.network || cfg.Address != c.address {
			t.Errorf("%s: got %q %q", c.arg, cfg.Network, cfg.Address)
		}
	}
	cfg, _ := parseConfig([]string{"--rtorrent", "tcp:h:1"}, noEnv)
	if cfg.Listen != "127.0.0.1:8177" || cfg.Data != "./agos-data" || cfg.Poll != 5*time.Second || cfg.Timeout != 10*time.Second {
		t.Errorf("defaults wrong: %+v", cfg)
	}
}

func TestParseConfigErrors(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"--rtorrent", ""},
		{"--rtorrent", "bogus"},
		{"--rtorrent", "unix:"},
		{"--rtorrent", "tcp:"},
		{"--rtorrent", "http:x"},
	} {
		_, err := parseConfig(args, noEnv)
		if err == nil || !strings.Contains(err.Error(), "--rtorrent") {
			t.Errorf("%v: want error naming --rtorrent, got %v", args, err)
		}
	}
	if _, err := parseConfig([]string{"--rtorrent", "tcp:h:1", "--poll", "x"}, noEnv); err == nil {
		t.Error("bad poll should fail")
	}
	for _, bad := range []string{"x", "0s", "-1s"} {
		if _, err := parseConfig([]string{"--rtorrent", "tcp:h:1", "--timeout", bad}, noEnv); err == nil {
			t.Errorf("--timeout %s should fail", bad)
		}
	}
	if cfg, err := parseConfig([]string{"--rtorrent", "tcp:h:1", "--timeout", "2s"}, noEnv); err != nil || cfg.Timeout != 2*time.Second {
		t.Errorf("--timeout 2s: %+v %v", cfg, err)
	}
}

func TestParseConfigEnv(t *testing.T) {
	env := map[string]string{
		"AGOS_RTORRENT": "unix:/e.sock", "AGOS_LISTEN": ":1", "AGOS_DATA": "/d", "AGOS_POLL": "2s",
	}
	get := func(k string) string { return env[k] }
	cfg, err := parseConfig(nil, get)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "/e.sock" || cfg.Listen != ":1" || cfg.Data != "/d" || cfg.Poll != 2*time.Second {
		t.Errorf("env not applied: %+v", cfg)
	}
	cfg, _ = parseConfig([]string{"--rtorrent", "tcp:h:9", "--listen", ":2"}, get)
	if cfg.Network != "tcp" || cfg.Listen != ":2" {
		t.Errorf("flag should win: %+v", cfg)
	}
}

func TestParseConfigValidatesTCPAddresses(t *testing.T) {
	for _, arg := range []string{"tcp:nohostport", "tcp:5000", "tcp:host:", "tcp::", "tcp:a:b:c"} {
		_, err := parseConfig([]string{"--rtorrent", arg}, noEnv)
		if err == nil || !strings.Contains(err.Error(), "--rtorrent") {
			t.Errorf("%s: want an error naming --rtorrent, got %v", arg, err)
		}
	}
	for _, arg := range []string{"tcp:127.0.0.1:5000", "tcp:[::1]:5000", "tcp:seedbox:5000"} {
		if _, err := parseConfig([]string{"--rtorrent", arg}, noEnv); err != nil {
			t.Errorf("%s: %v", arg, err)
		}
	}
}

func TestParseConfigBase(t *testing.T) {
	cfg, err := parseConfig([]string{"--rtorrent", "tcp:h:1"}, noEnv)
	if err != nil || cfg.Base != "" {
		t.Errorf("default base: %q, %v", cfg.Base, err)
	}
	for in, want := range map[string]string{"/agos": "/agos", "agos/": "/agos", "/apps/agos/": "/apps/agos"} {
		cfg, err := parseConfig([]string{"--rtorrent", "tcp:h:1", "--base", in}, noEnv)
		if err != nil || cfg.Base != want {
			t.Errorf("--base %q: %q, %v; want %q", in, cfg.Base, err, want)
		}
	}
	env := map[string]string{"AGOS_RTORRENT": "tcp:h:1", "AGOS_BASE": "/fromenv"}
	cfg, err = parseConfig(nil, func(k string) string { return env[k] })
	if err != nil || cfg.Base != "/fromenv" {
		t.Errorf("AGOS_BASE: %q, %v", cfg.Base, err)
	}
	for _, bad := range []string{"/a/../b", "http://x/y", "/a b", "/a?x", "/a#x", "/a\tb"} {
		_, err := parseConfig([]string{"--rtorrent", "tcp:h:1", "--base", bad}, noEnv)
		if err == nil || !strings.Contains(err.Error(), "--base") {
			t.Errorf("--base %q: want an error naming --base, got %v", bad, err)
		}
	}
}

func TestHelpPrintsUsage(t *testing.T) {
	for _, flag := range []string{"--help", "-h"} {
		_, err := parseConfig([]string{flag}, noEnv)
		if !errors.Is(err, errHelp) {
			t.Errorf("%s: err = %v, want errHelp", flag, err)
		}
	}
	var b strings.Builder
	printUsage(&b)
	for _, want := range []string{"--rtorrent", "--listen", "--data", "--poll", "--base", "AGOS_BASE", "--version", "AGOS_RTORRENT"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("usage lacks %s:\n%s", want, b.String())
		}
	}
}

type stubDirs struct {
	mu        sync.Mutex
	failFirst int
	calls     int
	protected []string
}

func (s *stubDirs) DefaultDir(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.calls <= s.failFirst {
		return "", errors.New("rtorrent is down")
	}
	return "/data/dl", nil
}

func (s *stubDirs) ProtectDefault(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.protected = append(s.protected, p)
}

func TestProtectDefaultDirRetriesUntilRtorrentAnswers(t *testing.T) {
	s := &stubDirs{failFirst: 3}
	protectDefaultDir(context.Background(), s, time.Millisecond, nil)
	if s.calls != 4 || len(s.protected) != 1 || s.protected[0] != "/data/dl" {
		t.Errorf("calls=%d protected=%v", s.calls, s.protected)
	}
}

func TestProtectDefaultDirReportsTheFirstTryWhetherOrNotItWorked(t *testing.T) {
	s := &stubDirs{failFirst: 1 << 30}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan struct{})
	go protectDefaultDir(ctx, s, time.Hour, func() { close(first) })
	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("no report after a failed first try")
	}
}

func TestProtectDefaultDirStopsWithTheContext(t *testing.T) {
	s := &stubDirs{failFirst: 1 << 30}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { protectDefaultDir(ctx, s, time.Millisecond, nil); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("did not stop")
	}
}

func startRun(t *testing.T, cfg Config) (base string, stop func() error) {
	t.Helper()
	return startRunIn(t, cfg, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// startRunIn runs against the data folder dir and logs to logger.
func startRunIn(t *testing.T, cfg Config, dir string, logger *slog.Logger) (base string, stop func() error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	auth.BcryptCost = bcrypt.MinCost // bcrypt at the real cost is slow under -race
	cfg.Data = dir
	cfg.Poll = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, ln, logger) }()
	return "http://" + ln.Addr().String(), func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(6 * time.Second):
			return errors.New("run did not return after cancel")
		}
	}
}

func TestRunServesTheInterfaceWhileRtorrentIsDown(t *testing.T) {
	base, stop := startRun(t, Config{Network: "unix", Address: filepath.Join(t.TempDir(), "none.sock")})
	for _, p := range []string{"/healthz", "/api/me", "/"} {
		res, err := httpClient.Get(base + p)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Errorf("GET %s: %d", p, res.StatusCode)
		}
	}
	if err := stop(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

func TestRunWithAFakeRtorrentProtectsTheDefaultDirAndShutsDownCleanly(t *testing.T) {
	f := fake.New(t)
	f.SetDefaultDir("/data/dl")
	// Strictly inside its own parent folder, so only the protected-path rule
	// can refuse this one.
	f.Add(fake.T{Hash: "H1", Name: "dl", Directory: "/data", BasePath: "/data/dl"})
	network, address := f.Addr()
	base, stop := startRun(t, Config{Network: network, Address: address})

	send := func(method, path, body string, cookie *http.Cookie) *http.Response {
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("X-Agos", "1")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	res := send("POST", "/api/setup", `{"name":"tala","password":"correct horse battery"}`, nil)
	if res.StatusCode != 200 || len(res.Cookies()) == 0 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
	cookie := res.Cookies()[0]
	// Wait for the poller to load the torrent.
	deadline := time.Now().Add(5 * time.Second)
	for send("GET", "/api/torrents/H1/files", "", cookie).StatusCode != 200 {
		if time.Now().After(deadline) {
			t.Fatal("the poller never loaded the torrent")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The default download folder was protected at start.
	if res = send("POST", "/api/actions", `{"kind":"remove","hashes":["H1"],"withData":true}`, cookie); res.StatusCode != 400 {
		t.Errorf("deleting the default download folder: %d, want 400", res.StatusCode)
	}
	if err := stop(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

// httpClient opens a connection per request: an idle keep-alive connection, or one
// the transport dialled and never used, would make Shutdown wait its five seconds.
var httpClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

type fakeSweeper struct{ ok chan bool }

func (f *fakeSweeper) Snapshot() state.Snapshot { return state.Snapshot{RtOK: <-f.ok} }

type countSweep struct{ n chan struct{} }

func (c *countSweep) Sweep() { c.n <- struct{}{} }

func TestSweepWaitsForTheFirstGoodPoll(t *testing.T) {
	st := &fakeSweeper{ok: make(chan bool, 3)}
	mv := &countSweep{n: make(chan struct{}, 3)}
	st.ok <- false
	st.ok <- false
	st.ok <- true
	sweepAfterFirstPoll(context.Background(), st, mv, time.Millisecond)
	if len(mv.n) != 1 {
		t.Fatalf("swept %d times, want once, after rtorrent answered", len(mv.n))
	}
}

func TestParseConfigNeedsExactlyOneClient(t *testing.T) {
	_, err := parseConfig([]string{"--rtorrent", "tcp:h:1", "--qbittorrent", "http://h:8080"}, noEnv)
	if err == nil || err.Error() != "Give --rtorrent or --qbittorrent, not both." {
		t.Errorf("both: %v", err)
	}
	_, err = parseConfig(nil, noEnv)
	if err == nil || err.Error() != "Say where the torrent client is: --rtorrent unix:/path or --qbittorrent http://host:8080." {
		t.Errorf("neither: %v", err)
	}
	env := map[string]string{"AGOS_RTORRENT": "tcp:h:1", "AGOS_QBITTORRENT": "http://h:8080"}
	if _, err = parseConfig(nil, func(k string) string { return env[k] }); err == nil {
		t.Error("both in the environment should fail")
	}
}

func TestParseConfigQbittorrent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(file, []byte("from file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"AGOS_QBITTORRENT_USER": "alma", "AGOS_QBITTORRENT_PASSWORD": "from env"}
	get := func(k string) string { return env[k] }
	cfg, err := parseConfig([]string{"--qbittorrent", "http://h:8080/qbt"}, get)
	if err != nil || cfg.QbtURL != "http://h:8080/qbt" || cfg.QbtUser != "alma" || cfg.QbtPassword != "from env" {
		t.Fatalf("env: %+v %v", cfg, err)
	}
	// The file wins over the environment, and loses one trailing newline.
	cfg, err = parseConfig([]string{"--qbittorrent", "http://h:8080", "--qbittorrent-user", "bo", "--qbittorrent-password-file", file}, get)
	if err != nil || cfg.QbtPassword != "from file" || cfg.QbtUser != "bo" {
		t.Fatalf("file: %+v %v", cfg, err)
	}
	if err := os.WriteFile(file, []byte("a\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, _ = parseConfig([]string{"--qbittorrent", "http://h:8080", "--qbittorrent-password-file", file}, noEnv); cfg.QbtPassword != "a\n" {
		t.Errorf("only one newline goes: %q", cfg.QbtPassword)
	}
	// An unreadable file names its path and nothing else.
	missing := filepath.Join(t.TempDir(), "nope")
	_, err = parseConfig([]string{"--qbittorrent", "http://h:8080", "--qbittorrent-password-file", missing}, get)
	if err == nil || !strings.Contains(err.Error(), missing) || strings.Contains(err.Error(), "from env") {
		t.Errorf("missing file: %v", err)
	}
	if _, err = parseConfig([]string{"--qbittorrent", "h:8080"}, noEnv); err == nil || !strings.Contains(err.Error(), "--qbittorrent") {
		t.Errorf("bad address: %v", err)
	}
	if _, err = parseConfig([]string{"--qbittorrent", "http://h:8080", "--qbittorrent-password", "x"}, noEnv); err == nil {
		t.Error("there must be no --qbittorrent-password flag")
	}
}

func TestPasswordEnvIsNotEchoedByHelp(t *testing.T) {
	env := map[string]string{"AGOS_QBITTORRENT_PASSWORD": "s3cret-pass", "AGOS_QBITTORRENT": "http://h:8080"}
	if _, err := parseConfig([]string{"--help"}, func(k string) string { return env[k] }); !errors.Is(err, errHelp) {
		t.Fatal(err)
	}
	var b strings.Builder
	printUsage(&b)
	if strings.Contains(b.String(), "s3cret-pass") {
		t.Error("usage echoes the password")
	}
	for _, want := range []string{"--qbittorrent", "AGOS_QBITTORRENT_PASSWORD", "--qbittorrent-password-file", "AGOS_TIMEOUT"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("usage lacks %s", want)
		}
	}
}

func TestTimeoutEnvNames(t *testing.T) {
	parse := func(env map[string]string) time.Duration {
		cfg, err := parseConfig([]string{"--rtorrent", "tcp:h:1"}, func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Timeout
	}
	if d := parse(map[string]string{"AGOS_RT_TIMEOUT": "3s"}); d != 3*time.Second {
		t.Errorf("AGOS_RT_TIMEOUT alone: %v", d)
	}
	if d := parse(map[string]string{"AGOS_TIMEOUT": "4s"}); d != 4*time.Second {
		t.Errorf("AGOS_TIMEOUT alone: %v", d)
	}
	if d := parse(map[string]string{"AGOS_TIMEOUT": "4s", "AGOS_RT_TIMEOUT": "3s"}); d != 4*time.Second {
		t.Errorf("AGOS_TIMEOUT must win: %v", d)
	}
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// call sends one request as a signed-in user and returns the status and body.
func call(t *testing.T, base, method, path, ctype string, body []byte, cookie *http.Cookie) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, bytes.NewReader(body))
	req.Header.Set("X-Agos", "1")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func signIn(t *testing.T, base, path string) *http.Cookie {
	t.Helper()
	req, _ := http.NewRequest("POST", base+path, strings.NewReader(`{"name":"tala","password":"correct horse battery"}`))
	req.Header.Set("X-Agos", "1")
	res, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || len(res.Cookies()) == 0 {
		t.Fatalf("%s: %d", path, res.StatusCode)
	}
	return res.Cookies()[0]
}

func magnetBody(t *testing.T, hash string) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("links", "magnet:?xt=urn:btih:"+hash)
	w.Close()
	return w.FormDataContentType(), b.Bytes()
}

func TestRunAgainstQbittorrentServesAndKeepsThePasswordOutOfTheLog(t *testing.T) {
	q := qfake.New("2.11.2")
	defer q.Close()
	q.SetLogin("alma", "s3cret-pass")
	logs := &lockedBuf{}
	base, stop := startRunIn(t, Config{QbtURL: q.URL(), QbtUser: "alma", QbtPassword: "s3cret-pass"}, t.TempDir(), slog.New(slog.NewTextHandler(logs, nil)))
	cookie := signIn(t, base, "/api/setup")
	if code, _ := call(t, base, "GET", "/api/shows", "", nil, cookie); code != 200 {
		t.Errorf("GET /api/shows: %d", code)
	}
	if err := stop(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	if strings.Contains(logs.String(), "s3cret-pass") {
		t.Errorf("the log holds the password:\n%s", logs.String())
	}
}

func TestRunWithARefusedSignInServesAndLogsOneLine(t *testing.T) {
	q := qfake.New("2.11.2")
	defer q.Close()
	q.SetLogin("alma", "right-pass")
	logs := &lockedBuf{}
	base, stop := startRunIn(t, Config{QbtURL: q.URL(), QbtUser: "alma", QbtPassword: "wrong-pass"}, t.TempDir(), slog.New(slog.NewTextHandler(logs, nil)))
	cookie := signIn(t, base, "/api/setup")
	if code, _ := call(t, base, "GET", "/api/shows", "", nil, cookie); code != 200 {
		t.Errorf("GET /api/shows: %d", code)
	}
	time.Sleep(300 * time.Millisecond) // several polls
	if err := stop(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	if q.Logins() != 1 {
		t.Errorf("%d sign-in attempts, want 1: nothing may retry a refused sign-in", q.Logins())
	}
	out := logs.String()
	if strings.Contains(out, "wrong-pass") || strings.Contains(out, "right-pass") {
		t.Errorf("the log holds a password:\n%s", out)
	}
	if n := strings.Count(out, "refused the sign-in"); n != 1 {
		t.Errorf("%d refused lines, want 1:\n%s", n, out)
	}
}

func TestSwitchingClientKeepsFollowsAndGrabs(t *testing.T) {
	const hash = "0123456789ABCDEF0123456789ABCDEF01234567"
	dir := t.TempDir()
	seed, err := db.Open(filepath.Join(dir, "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	showID, err := seed.CreateShow(db.ShowRow{Name: "Example Show", Spec: `{"match":{"mode":"contains","words":["example","show"]}}`, Enabled: true, Source: "agos"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.AddGrab(db.Grab{ShowID: showID, Episode: "S01E01", Hash: hash, Title: "Example.Show.S01E01", At: 1, State: "grabbed", Source: "agos"}); err != nil {
		t.Fatal(err)
	}
	seed.Close()

	rtf := fake.New(t)
	rtf.SetDefaultDir("/data/dl")
	network, address := rtf.Addr()
	logs := &lockedBuf{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	base, stop := startRunIn(t, Config{Network: network, Address: address}, dir, logger)
	signIn(t, base, "/api/setup")
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), "client changed") {
		t.Errorf("a first start is no change:\n%s", logs.String())
	}

	q := qfake.New("2.11.2")
	defer q.Close()
	q.Add(qfake.Torrent{Hash: hash, Name: "Example.Show.S01E01", State: "stalledUP", Progress: 1, Size: 10, SavePath: "/dl"})
	q.SetFiles(hash, []qfake.File{{Name: "a.mkv", Size: 10}})
	base, stop = startRunIn(t, Config{QbtURL: q.URL()}, dir, logger)
	cookie := signIn(t, base, "/api/login")
	if !strings.Contains(logs.String(), "client changed from rtorrent to qbittorrent; follows, feeds and grabs are kept") {
		t.Errorf("no switch line:\n%s", logs.String())
	}
	var shows struct {
		Shows []struct{ Name string } `json:"shows"`
	}
	code, body := call(t, base, "GET", "/api/shows", "", nil, cookie)
	if code != 200 || json.Unmarshal(body, &shows) != nil || len(shows.Shows) != 1 || shows.Shows[0].Name != "Example Show" {
		t.Errorf("GET /api/shows: %d %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, _ := call(t, base, "GET", "/api/torrents/"+hash+"/files", "", nil, cookie); c == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the poller never loaded the torrent")
		}
		time.Sleep(20 * time.Millisecond)
	}
	ctype, mp := magnetBody(t, strings.ToLower(hash))
	code, body = call(t, base, "POST", "/api/torrents", ctype, mp, cookie)
	if code != 200 || !strings.Contains(string(body), `"already_here"`) {
		t.Errorf("a grab of a held hash in lower case: %d %s", code, body)
	}
	time.Sleep(100 * time.Millisecond)
	for _, c := range q.Calls() {
		if strings.HasSuffix(c.Path, "torrents/add") {
			t.Errorf("a held torrent was added again")
		}
	}
	if err := stop(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	if n := strings.Count(logs.String(), "client changed"); n != 1 {
		t.Errorf("%d switch lines, want 1", n)
	}
}

func TestParseConfigRefusesCredentialsInTheAddress(t *testing.T) {
	for _, addr := range []string{"http://alma:hunter2@h:8080", "http://alma@h:8080/qbt", " http://:hunter2@h:8080 "} {
		_, err := parseConfig([]string{"--qbittorrent", addr}, noEnv)
		if err == nil || !strings.Contains(err.Error(), "not in the address") {
			t.Errorf("%q: %v", addr, err)
			continue
		}
		if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "alma") || strings.Contains(err.Error(), "h:8080") {
			t.Errorf("the error echoes the address: %v", err)
		}
	}
	if cfg, err := parseConfig([]string{"--qbittorrent", "  http://h:8080  "}, noEnv); err != nil || cfg.QbtURL != "http://h:8080" {
		t.Errorf("a padded address: %+v %v", cfg, err)
	}
}

func TestRunWithQbittorrentDownServesAndLogsOneLine(t *testing.T) {
	q := qfake.New("2.11.2")
	dead := q.URL()
	q.Close()
	logs := &lockedBuf{}
	base, stop := startRunIn(t, Config{QbtURL: dead, QbtUser: "alma", QbtPassword: "s3cret-pass"}, t.TempDir(), slog.New(slog.NewTextHandler(logs, nil)))
	cookie := signIn(t, base, "/api/setup")
	if code, _ := call(t, base, "GET", "/api/shows", "", nil, cookie); code != 200 {
		t.Errorf("GET /api/shows: %d", code)
	}
	if err := stop(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	out := logs.String()
	if strings.Contains(out, "s3cret-pass") {
		t.Errorf("the log holds the password:\n%s", out)
	}
	if n := strings.Count(out, "is not answering yet"); n != 1 {
		t.Errorf("%d not-answering lines, want 1:\n%s", n, out)
	}
}

func TestRunRefusesATooOldQbittorrentNamingBothVersions(t *testing.T) {
	q := qfake.New("2.8.2")
	defer q.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	auth.BcryptCost = bcrypt.MinCost
	cfg := Config{QbtURL: q.URL(), Data: t.TempDir(), Poll: 50 * time.Millisecond}
	err = run(context.Background(), cfg, ln, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "2.8.2") || !strings.Contains(err.Error(), "2.8.3") {
		t.Fatalf("run = %v, want an error naming 2.8.2 and 2.8.3", err)
	}
}

// Found after start, a too-old qBittorrent does not stop Agos: it serves, the
// poll fails with the sentence, and nothing signs in on a timer.
func TestRunKeepsServingWhenATooOldVersionIsFoundAfterStart(t *testing.T) {
	q := qfake.New("2.8.2")
	defer q.Close()
	q.SetLogin("alma", "pw")
	q.DropNext("auth/login", 1) // down at start
	logs := &lockedBuf{}
	base, stop := startRunIn(t, Config{QbtURL: q.URL(), QbtUser: "alma", QbtPassword: "pw"}, t.TempDir(), slog.New(slog.NewTextHandler(logs, nil)))
	time.Sleep(400 * time.Millisecond)
	res, err := httpClient.Get(base + "/healthz")
	if err != nil || res.StatusCode != 200 {
		t.Errorf("healthz: %v %v", res, err)
	}
	if res != nil {
		res.Body.Close()
	}
	if err := stop(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	if q.Logins() != 1 {
		t.Errorf("%d sign-ins, want 1", q.Logins())
	}
	if strings.Contains(logs.String(), "pw") {
		t.Errorf("the log holds the password:\n%s", logs.String())
	}
}
