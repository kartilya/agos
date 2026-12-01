package qbit

import (
	"context"
	"errors"
	"sync"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit/fake"
)

// A second 403 straight after a sign-in that worked is not a refused sign-in:
// the name and password are fine, qBittorrent just won't do this call.
func TestForbiddenAfterAGoodSignInIsUnavailableNotRefused(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Fail("torrents/info", 403)
	_, err := c.get(context.Background(), "torrents/info", nil)
	if !errors.Is(err, client.ErrUnavailable) || errors.Is(err, client.ErrSignInRefused) {
		t.Fatalf("err = %v, want ErrUnavailable and not ErrSignInRefused", err)
	}
	if c.isRefused() {
		t.Fatal("the refused state was set although the sign-in worked")
	}
	// Other calls still go out.
	if _, err := c.get(context.Background(), "app/webapiVersion", nil); err != nil {
		t.Fatalf("another call = %v", err)
	}
}

func TestARefusalIsAlsoUnavailable(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	c := newClient(t, s, "admin", "wrong")
	err := c.Connect(context.Background())
	if !errors.Is(err, client.ErrSignInRefused) || !errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("Connect = %v, want both errors", err)
	}
	_, err = c.get(context.Background(), "torrents/info", nil)
	if !errors.Is(err, client.ErrSignInRefused) || !errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("a call in the refused state = %v, want both errors", err)
	}
	if s.Logins() != 1 {
		t.Fatalf("logins = %d", s.Logins())
	}
}

func runTogether(n int, fn func() error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = fn()
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

func TestConcurrentRetriesSendOneSignIn(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	c := newClient(t, s, "admin", "wrong")
	_ = c.Connect(context.Background())
	s.Slow(80e6) // 80 ms: every retry is waiting when the first one is sent
	for i, err := range runTogether(10, func() error { return c.RetrySignIn(context.Background()) }) {
		if !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("retry %d = %v", i, err)
		}
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d, want 2 (the start and one retry)", s.Logins())
	}
}

func TestConcurrentGoodRetriesSendOneSignIn(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	c := newClient(t, s, "admin", "wrong")
	_ = c.Connect(context.Background())
	s.SetLogin("admin", "wrong")
	s.Slow(80e6)
	for i, err := range runTogether(10, func() error { return c.RetrySignIn(context.Background()) }) {
		if err != nil {
			t.Fatalf("retry %d = %v", i, err)
		}
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d, want 2", s.Logins())
	}
}

// A retry that meets a poll's own failed re-login adds no second request.
func TestRetryRacingARefusedCallSendsOneSignIn(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.SetLogin("admin", "changed")
	s.ExpireSession()
	s.Slow(40e6)
	var wg sync.WaitGroup
	wg.Add(2)
	var getErr, retryErr error
	start := make(chan struct{})
	go func() {
		defer wg.Done()
		<-start
		_, getErr = c.get(context.Background(), "torrents/info", nil)
	}()
	go func() {
		defer wg.Done()
		<-start
		retryErr = c.RetrySignIn(context.Background())
	}()
	close(start)
	wg.Wait()
	if !errors.Is(getErr, client.ErrSignInRefused) || !errors.Is(retryErr, client.ErrSignInRefused) {
		t.Fatalf("get = %v, retry = %v", getErr, retryErr)
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d, want 2 (the start and one more)", s.Logins())
	}
}

func TestRetryLearnsTheVersionWithoutAnotherSignIn(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	c := newClient(t, s, "admin", "wrong")
	if err := c.Connect(context.Background()); !errors.Is(err, client.ErrSignInRefused) {
		t.Fatal(err)
	}
	if c.Capabilities().TorrentFile {
		t.Fatal("the torrent file is offered before the version is known")
	}
	s.SetLogin("admin", "wrong")
	if err := c.RetrySignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !c.Capabilities().TorrentFile {
		t.Error("the torrent file is not offered after a good retry")
	}
	if s.Logins() != 2 {
		t.Fatalf("logins = %d, want 2", s.Logins())
	}
}

func TestRetryThatCannotReachItIsUnavailableAndNotRefused(t *testing.T) {
	s := fake.New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "pw")
	c := newClient(t, s, "admin", "pw")
	s.DropNext("auth/login", 1)
	err := c.RetrySignIn(context.Background())
	if !errors.Is(err, client.ErrUnavailable) || errors.Is(err, client.ErrSignInRefused) {
		t.Fatalf("err = %v", err)
	}
	if c.isRefused() {
		t.Fatal("refused state set by an unanswered sign-in")
	}
}
