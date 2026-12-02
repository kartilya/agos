package api

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/crypto/bcrypt"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/qbit"
	qfake "getagos.app/agos/internal/qbit/fake"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/state"
)

// newRefusedEnv is a server over a fake qBittorrent that wants the password
// "right", with a client that sends "wrong". Agos has started and met the
// refusal: the store has polled once and stopped.
func newRefusedEnv(t *testing.T) *qbitEnv {
	t.Helper()
	auth.BcryptCost = bcrypt.MinCost
	f := qfake.New("2.11.2")
	t.Cleanup(f.Close)
	f.SetLogin("admin", "right")
	c, err := qbit.New(qbit.Config{BaseURL: f.URL(), User: "admin", Password: "wrong", Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	clk := &testClock{t: time.Unix(1_700_000_000, 0)}
	store := state.New(c, d, clk.Now)
	q := queue.New(queue.RealClock{}, queue.WithClientName(c.Name()))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	deps := Deps{
		Store: store, Queue: q, Client: c, DB: d, Auth: auth.New(d, clk.Now),
		Static: fstest.MapFS{"index.html": {Data: []byte("<html>index</html>")}},
		Clock:  clk.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		KeepAlive: time.Hour, DetailTimeout: 100 * time.Millisecond,
	}
	h := New(deps)
	e := &env{t: t, db: d, store: store, queue: q, auth: deps.Auth, clock: clk, srv: httptest.NewServer(h)}
	t.Cleanup(func() {
		e.srv.Close()
		cancel()
		<-done
		d.Close()
	})
	_ = c.Connect(context.Background()) // as main does: refused, and Agos serves anyway
	store.Poll(context.Background())
	e.signIn()
	return &qbitEnv{env: e, fake: f, client: c, deps: deps, server: h.(*server)}
}

func TestRetryMakesOneAttemptAndResumes(t *testing.T) {
	e := newRefusedEnv(t)
	if s := e.store.Snapshot(); s.RtOK || s.Reason != "signin_refused" {
		t.Fatalf("before: rtOK %v reason %q", s.RtOK, s.Reason)
	}
	var me clientBlock
	e.do("GET", "/api/me", nil).json(t, &me)
	if me.Client.Can.TorrentFile {
		t.Fatal("the torrent file is offered before the version is known")
	}
	logins := e.fake.Logins()

	e.fake.SetLogin("admin", "wrong") // qBittorrent now accepts what Agos sends
	r := e.do("POST", "/api/client/retry", nil)
	if r.status != 204 || len(r.body) != 0 {
		t.Fatalf("retry = %d %s", r.status, r.body)
	}
	if got := e.fake.Logins() - logins; got != 1 {
		t.Fatalf("%d sign-in requests for one retry, want 1", got)
	}
	e.store.Poll(context.Background())
	if s := e.store.Snapshot(); !s.RtOK || s.Reason != "" {
		t.Errorf("after: rtOK %v reason %q", s.RtOK, s.Reason)
	}
	if got := e.fake.Logins() - logins; got != 1 {
		t.Errorf("%d sign-in requests after polling again, want 1", got)
	}
	me = clientBlock{}
	e.do("GET", "/api/me", nil).json(t, &me)
	if !me.Client.Can.TorrentFile {
		t.Error("/api/me does not report the torrent file after the retry")
	}
}

func TestRetryRefusedAgainIs409AndStillStopped(t *testing.T) {
	e := newRefusedEnv(t)
	logins := e.fake.Logins()
	r := e.do("POST", "/api/client/retry", nil)
	if r.status != 409 || r.errText(t) != "qBittorrent refused the name or password." {
		t.Fatalf("retry = %d %s", r.status, r.body)
	}
	if got := e.fake.Logins() - logins; got != 1 {
		t.Fatalf("%d sign-in requests, want 1", got)
	}
	before := len(e.fake.Calls())
	for i := 0; i < 5; i++ {
		e.store.Poll(context.Background())
	}
	if after := len(e.fake.Calls()); after != before {
		t.Errorf("the poller sent %d requests while stopped", after-before)
	}
	if s := e.store.Snapshot(); s.RtOK || s.Reason != "signin_refused" {
		t.Errorf("rtOK %v reason %q", s.RtOK, s.Reason)
	}
}

func TestRetryTwoAtOnceSendOneSignIn(t *testing.T) {
	e := newRefusedEnv(t)
	e.fake.Slow(30 * time.Millisecond)
	logins := e.fake.Logins()
	got := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() { got <- e.do("POST", "/api/client/retry", nil).status }()
	}
	for i := 0; i < 2; i++ {
		if st := <-got; st != 409 {
			t.Errorf("status %d", st)
		}
	}
	if n := e.fake.Logins() - logins; n != 1 {
		t.Errorf("%d sign-in requests for two clicks, want 1", n)
	}
}

func TestRetryNotAnsweringIs503(t *testing.T) {
	e := newRefusedEnv(t)
	e.fake.DropNext("auth/login", 1)
	r := e.do("POST", "/api/client/retry", nil)
	if r.status != 503 || r.errText(t) != "qBittorrent hasn't answered. Try again in a moment." {
		t.Fatalf("retry = %d %s", r.status, r.body)
	}
}

func TestRetryNeedsASessionAndTheHeader(t *testing.T) {
	e := newRefusedEnv(t)
	logins := e.fake.Logins()
	if r := e.do("POST", "/api/client/retry", nil, anon()); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
	if r := e.do("POST", "/api/client/retry", nil, noCSRF()); r.status != 403 {
		t.Errorf("without X-Agos: %d", r.status)
	}
	if n := e.fake.Logins() - logins; n != 0 {
		t.Errorf("%d sign-in requests from refused calls", n)
	}
}

func TestRetryWithRtorrentIs404(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	r := e.do("POST", "/api/client/retry", nil)
	if r.status != 404 || r.errText(t) != "Not available with rtorrent." {
		t.Fatalf("retry = %d %s", r.status, r.body)
	}
}

func TestRetryNeverPutsThePasswordInAReply(t *testing.T) {
	e := newRefusedEnv(t)
	r := e.do("POST", "/api/client/retry", nil)
	if strings.Contains(string(r.body), "wrong") || strings.Contains(string(r.body), "right") {
		t.Errorf("reply = %s", r.body)
	}
}

// A good sign-in followed by a version read that fails still ends the refused
// state, so the poller must be let go; it meets the outage as any other.
func TestRetryResumesWhenTheSignInWorkedButTheVersionReadFailed(t *testing.T) {
	e := newRefusedEnv(t)
	e.fake.SetLogin("admin", "wrong")
	e.fake.Fail("app/webapiVersion", 500)
	r := e.do("POST", "/api/client/retry", nil)
	if r.status != 503 {
		t.Fatalf("retry = %d %s, want 503", r.status, r.body)
	}
	before := len(e.fake.Calls())
	e.store.Poll(context.Background())
	if len(e.fake.Calls()) == before {
		t.Fatal("the poller stayed paused after a good sign-in")
	}
	if s := e.store.Snapshot(); !s.RtOK || s.Reason != "" {
		t.Errorf("rtOK %v reason %q", s.RtOK, s.Reason)
	}
}
