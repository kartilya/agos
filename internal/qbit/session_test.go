package qbit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit/fake"
)

func newClient(t *testing.T, s *fake.Server, user, pass string) *Client {
	t.Helper()
	c, err := New(Config{BaseURL: s.URL(), User: user, Password: pass, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestConnectLogsInAndReadsVersion(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.Logins() != 1 {
		t.Fatalf("logins = %d", s.Logins())
	}
	if a, b, p := c.APIVersion(); a != 2 || b != 11 || p != 2 {
		t.Fatalf("version = %d.%d.%d", a, b, p)
	}
}

func TestTooOldIsRefusedWithBothVersions(t *testing.T) {
	s := fake.New("2.8.2")
	defer s.Close()
	err := newClient(t, s, "", "").Connect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "2.8.2") || !strings.Contains(err.Error(), "2.8.3") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoginRefusedIsNotRetried(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	c := newClient(t, s, "admin", "wrong")
	if err := c.Connect(context.Background()); !errors.Is(err, client.ErrSignInRefused) {
		t.Fatalf("Connect = %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := c.get(context.Background(), "torrents/info", nil); !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("call %d = %v", i, err)
		}
	}
	if s.Logins() != 1 {
		t.Fatalf("logins = %d", s.Logins())
	}
}

func TestRetrySignInMakesExactlyOneAttempt(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	c := newClient(t, s, "admin", "wrong")
	_ = c.Connect(context.Background())
	if err := c.RetrySignIn(context.Background()); !errors.Is(err, client.ErrSignInRefused) {
		t.Fatalf("RetrySignIn with the wrong password = %v", err)
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d, want 2 after one retry", s.Logins())
	}
	s.SetLogin("admin", "wrong") // the fake now accepts what the client sends
	if err := c.RetrySignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.Logins() != 3 {
		t.Fatalf("logins = %d, want 3", s.Logins())
	}
	if _, err := c.get(context.Background(), "app/webapiVersion", nil); err != nil {
		t.Fatalf("call after a good retry = %v", err)
	}
}

func TestExpiredSessionLogsInOnceAndRetries(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.ExpireSession()
	if _, err := c.get(context.Background(), "app/webapiVersion", nil); err != nil {
		t.Fatal(err)
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d", s.Logins())
	}
}

func TestExpiredSessionWithRefusedLoginEntersRefusedState(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.SetLogin("admin", "changed")
	s.ExpireSession()
	for i := 0; i < 2; i++ {
		if _, err := c.get(context.Background(), "app/webapiVersion", nil); !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("call %d = %v", i, err)
		}
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d", s.Logins())
	}
}

func TestNoUserSkipsLogin(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	if err := newClient(t, s, "", "").Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.Logins() != 0 {
		t.Fatalf("logins = %d", s.Logins())
	}
}

func TestTimeoutIsUnavailable(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	c, _ := New(Config{BaseURL: s.URL(), Timeout: 100 * time.Millisecond})
	s.Slow(200 * time.Millisecond)
	if err := c.Connect(context.Background()); !errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestRefusedConnectionIsUnavailable(t *testing.T) {
	s := fake.New("2.11.2")
	u := s.URL()
	s.Close()
	c, _ := New(Config{BaseURL: u, Timeout: time.Second})
	if err := c.Connect(context.Background()); !errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestPasswordIsNeverInErrorsOrLogs(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c, _ := New(Config{BaseURL: s.URL(), User: "admin", Password: "hunter2-unique", Timeout: time.Second, Logger: log})
	err := c.Connect(context.Background())
	_, err2 := c.get(context.Background(), "torrents/info", url.Values{"filter": {"all"}})
	rerr := c.RetrySignIn(context.Background())
	for _, e := range []error{err, err2, rerr} {
		if e == nil || strings.Contains(e.Error(), "hunter2-unique") {
			t.Fatalf("error %v", e)
		}
	}
	if strings.Contains(buf.String(), "hunter2-unique") {
		t.Fatalf("log holds the password: %s", buf.String())
	}
}

func TestBasePathIsKept(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	c, _ := New(Config{BaseURL: s.URL() + "/qbt", Timeout: time.Second})
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := s.Calls()
	if len(calls) != 1 || calls[0].Path != "/qbt/api/v2/app/webapiVersion" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestNotFoundOnATorrentCall(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	c := newClient(t, s, "", "")
	if _, err := c.get(context.Background(), "torrents/properties", nil); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestNewRejectsBadURLs(t *testing.T) {
	for _, u := range []string{"", "nothing", "ftp://x", "http://"} {
		if _, err := New(Config{BaseURL: u}); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
}

func TestIdentityAndCapabilities(t *testing.T) {
	for v, file := range map[string]bool{"2.8.3": false, "2.8.11": true, "2.11.2": true} {
		s := fake.New(v)
		c := newClient(t, s, "", "")
		if err := c.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		caps := c.Capabilities()
		if caps.TorrentFile != file || !caps.Comment || caps.Mover || caps.Disks {
			t.Errorf("%s: caps %+v", v, caps)
		}
		s.Close()
	}
	c, _ := New(Config{BaseURL: "http://127.0.0.1:1"})
	if c.Kind() != client.KindQbittorrent || c.Name() != "qBittorrent" {
		t.Fatal("identity")
	}
}

func TestCheckLabel(t *testing.T) {
	c, _ := New(Config{BaseURL: "http://127.0.0.1:1"})
	for _, bad := range []string{"", `a\b`, "a\nb", "a\x00b"} {
		if err := c.CheckLabel(bad); !errors.Is(err, client.ErrBadLabel) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, ok := range []string{"tv", "Movies 4K", "a,b"} {
		if err := c.CheckLabel(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

func fireGets(c *Client, n int) []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = c.get(context.Background(), "app/webapiVersion", nil)
		}()
	}
	wg.Wait()
	return errs
}

func TestConcurrentExpiredCallsShareOneLogin(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.ExpireSession()
	for i, err := range fireGets(c, 10) {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d, want 2", s.Logins())
	}
}

func TestConcurrentExpiredCallsWithChangedPasswordSendOneRefusedLogin(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.SetLogin("admin", "changed")
	s.ExpireSession()
	for i, err := range fireGets(c, 10) {
		if !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d, want 2", s.Logins())
	}
}

func TestUnreadableVersionIsTruncated(t *testing.T) {
	s := fake.New(strings.Repeat("x", 5000))
	defer s.Close()
	err := newClient(t, s, "", "").Connect(context.Background())
	if err == nil || len(err.Error()) > 300 {
		t.Fatalf("err = %v", err)
	}
}

func TestCallerDeadlineIsUnavailableAndDeadlineExceeded(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	c := newClient(t, s, "", "")
	s.Slow(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.get(ctx, "app/webapiVersion", nil)
	if !errors.Is(err, client.ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, err := c.get(ctx2, "app/webapiVersion", nil); !errors.Is(err, context.Canceled) || errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("cancel err = %v", err)
	}
}

func TestOddLoginAnswerIsUnavailableNotRefused(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLoginBody("<html>proxy</html>")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); !errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if c.isRefused() {
		t.Fatal("refused state set")
	}
}

// qBittorrent 5.3.1 answers torrents/addTrackers 204 where 4.6.7 answers 200;
// both are success.
func TestNoContentIsSuccess(t *testing.T) {
	s := fake.New("2.16.2")
	defer s.Close()
	s.SetModernLogin(true)
	s.Add(fake.Torrent{Hash: "aa", Name: "x", State: "pausedUP", Progress: 1})
	c := newClient(t, s, "", "")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.AddTracker(context.Background(), "AA", "http://tracker.invalid/announce"); err != nil {
		t.Fatalf("AddTracker: %v", err)
	}
	tr, err := c.Trackers(context.Background(), "AA")
	if err != nil || len(tr) != 1 {
		t.Fatalf("Trackers = %v, %v", tr, err)
	}
}

// qBittorrent 5.3.1 answers a right login 204 with no body and a wrong one 401;
// 4.6.7 answers 200 "Ok." and 200 "Fails.". Both are a sign-in, and a wrong
// login is refused once and never retried.
func TestModernLoginAnswers(t *testing.T) {
	s := fake.New("2.16.2")
	defer s.Close()
	s.SetModernLogin(true)
	s.SetLogin("admin", "pw")
	if err := newClient(t, s, "admin", "pw").Connect(context.Background()); err != nil {
		t.Fatalf("right login: %v", err)
	}
	c := newClient(t, s, "admin", "wrong")
	before := s.Logins()
	if err := c.Connect(context.Background()); !errors.Is(err, client.ErrSignInRefused) {
		t.Fatalf("wrong login: %v", err)
	}
	if n := s.Logins() - before; n != 1 {
		t.Fatalf("%d attempts after the wrong login, want 1", n)
	}
	for range 3 {
		if _, err := c.List(context.Background()); !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("List after a refusal: %v", err)
		}
		if err := c.Connect(context.Background()); !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("Connect after a refusal: %v", err)
		}
	}
	if n := s.Logins() - before; n != 1 {
		t.Fatalf("%d attempts in all, want 1", n)
	}
}

// A qBittorrent that is not answering when Agos starts leaves the version
// unread; the first poll after it comes up reads it, so a 5.x server gets the
// verbs it has and the .torrent download turns on.
func TestVersionIsLearnedAfterADownStart(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.StrictVerbs(true)
	s.Add(fake.Torrent{Hash: hUp, Name: "Show.S01", State: "downloading"})
	c := newClient(t, s, "", "")
	s.DropNext("app/webapiVersion", 1)
	ctx := context.Background()
	if err := c.Connect(ctx); !errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("Connect = %v, want unavailable", err)
	}
	if c.Capabilities().TorrentFile {
		t.Fatal("the torrent file is offered before the version is known")
	}
	if _, err := c.List(ctx); err != nil {
		t.Fatal(err)
	}
	if a, b, _ := c.APIVersion(); a != 2 || b != 11 {
		t.Fatalf("version %d.%d after the first poll", a, b)
	}
	if !c.Capabilities().TorrentFile {
		t.Error("the torrent file is not offered once the version is known")
	}
	if err := c.Stop(ctx, hUp); err != nil {
		t.Errorf("Stop: %v", err)
	}
	if err := c.Start(ctx, hUp); err != nil {
		t.Errorf("Start: %v", err)
	}
	if err := c.AddMagnet(ctx, "magnet:?xt=urn:btih:"+hUp, "", client.AddOptions{Start: false}); err != nil {
		t.Errorf("add: %v", err)
	}
	add := callsTo(s, "torrents/add")
	if len(add) != 1 || add[0].Form.Get("stopped") != "true" || add[0].Form.Has("paused") {
		t.Errorf("add sent %v, want stopped only on 2.11", add)
	}
	if n := len(callsTo(s, "app/webapiVersion")); n != 2 {
		t.Errorf("%d version reads, want 2 (the dropped one and one more)", n)
	}
}

// Start and Stop learn the version themselves when nothing has polled yet.
func TestStopStartLearnTheVersionWhenNothingPolled(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.StrictVerbs(true)
	c := newClient(t, s, "", "")
	if err := c.Stop(context.Background(), hUp); err != nil {
		t.Fatalf("Stop on 2.11 with an unread version: %v", err)
	}
}

// A new sign-in marks the version stale, so an upgrade across 5.0 is noticed.
func TestVersionIsReadAgainAfterANewSignIn(t *testing.T) {
	s := fake.New("2.8.3")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.List(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(callsTo(s, "app/webapiVersion")); n != 1 {
		t.Fatalf("%d version reads while the session is the same, want 1", n)
	}
	s.SetVersion("2.11.2")
	s.ExpireSession()
	if _, err := c.List(ctx); err != nil {
		t.Fatal(err)
	}
	if a, b, _ := c.APIVersion(); a != 2 || b != 11 {
		t.Errorf("version %d.%d after a new session on 2.11", a, b)
	}
}

// Too old at start is an error naming both versions; found later, the poll
// fails with the same sentence and no sign-in is sent because of it.
func TestTooOldNamesBothVersions(t *testing.T) {
	s := fake.New("2.8.2")
	defer s.Close()
	c := newClient(t, s, "", "")
	err := c.Connect(context.Background())
	if !errors.Is(err, ErrTooOld) {
		t.Fatalf("Connect = %v", err)
	}
	if got := err.Error(); !strings.Contains(got, "2.8.2") || !strings.Contains(got, "2.8.3") {
		t.Errorf("the sentence %q does not name both versions", got)
	}
}

func TestTooOldLearnedLaterKeepsTheClientUnavailable(t *testing.T) {
	s := fake.New("2.8.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	s.DropNext("auth/login", 1)
	ctx := context.Background()
	if err := c.Connect(ctx); !errors.Is(err, client.ErrUnavailable) || errors.Is(err, ErrTooOld) {
		t.Fatalf("Connect = %v", err)
	}
	logins := s.Logins()
	for i := 0; i < 3; i++ {
		_, err := c.List(ctx)
		if !errors.Is(err, ErrTooOld) || !errors.Is(err, client.ErrUnavailable) {
			t.Fatalf("List = %v", err)
		}
	}
	if s.Logins() != logins+1 {
		t.Errorf("%d sign-ins for 3 polls, want 1 (the one the first poll needs)", s.Logins()-logins)
	}
}
