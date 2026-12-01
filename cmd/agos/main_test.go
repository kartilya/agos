package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"getagos.app/agos/internal/auth"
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
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	auth.BcryptCost = bcrypt.MinCost // bcrypt at the real cost is slow under -race
	cfg.Data = t.TempDir()
	cfg.Poll = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, ln, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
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
