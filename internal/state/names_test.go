package state

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
)

// logTo sends the default logger's output to a buffer for the test.
func logTo(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// named is a lister that knows what its client is called.
type named struct {
	*scripted
	name string
}

func (n named) Name() string { return n.name }

func namedRig(t *testing.T, name string) *rig {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	l := &scripted{}
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	return &rig{t: t, s: New(named{l, name}, d, c.now), l: l, d: d, clock: c}
}

func TestAFailedPollNamesTheClient(t *testing.T) {
	buf := logTo(t)
	r := namedRig(t, "qBittorrent")
	r.l.fail()
	r.s.Poll(context.Background())
	if out := buf.String(); !strings.Contains(out, "state: qBittorrent did not answer") || strings.Contains(out, "rtorrent") {
		t.Errorf("log = %s", out)
	}

	buf = logTo(t)
	plain := newRig(t) // a lister with no name is rtorrent
	plain.l.fail()
	plain.s.Poll(context.Background())
	if out := buf.String(); !strings.Contains(out, `msg="state: rtorrent did not answer"`) {
		t.Errorf("log = %s", out)
	}
}

func TestARefusedSignInIsLoggedOnceUntilSomethingChanges(t *testing.T) {
	buf := logTo(t)
	r := namedRig(t, "qBittorrent")
	refused := fmt.Errorf("%w: qBittorrent did not accept the user name and password", client.ErrSignInRefused)
	poll := func() { r.s.Poll(context.Background()) }
	count := func() int { return strings.Count(buf.String(), "refused the sign-in") }

	// The lister repeats its last answer; after the first refusal the poller
	// stops asking, and the later polls do nothing.
	r.l.add(result{err: refused})
	for i := 0; i < 4; i++ {
		poll()
	}
	if count() != 1 {
		t.Fatalf("logged %d times:\n%s", count(), buf)
	}
	if !strings.Contains(buf.String(), "qBittorrent") {
		t.Errorf("the line does not name the client: %s", buf)
	}

	// A different failure is logged as ever, and ends the refused state. The
	// poller stopped at the refusal, so someone has to start it again.
	r.s.Resume()
	r.l.add(result{err: errors.New("down")})
	poll()
	if !strings.Contains(buf.String(), "did not answer") {
		t.Errorf("a plain failure was not logged: %s", buf)
	}
	r.l.add(result{err: refused})
	poll()
	if count() != 2 {
		t.Errorf("a refusal after another failure should be logged again; logged %d times", count())
	}

	// A good poll also ends it (after Resume, as the poller stopped again).
	r.s.Resume()
	r.poll(tor("A", true))
	r.l.add(result{err: refused})
	poll()
	if count() != 3 {
		t.Errorf("a refusal after a good poll should be logged again; logged %d times", count())
	}
}

type hostsFail struct{ err error }

func (h hostsFail) TrackerHosts(context.Context, []string) (map[string]string, error) {
	return nil, h.err
}
func (hostsFail) Name() string { return "qBittorrent" }

func TestAFailedTrackerReadNamesTheClient(t *testing.T) {
	buf := logTo(t)
	r := newRig(t)
	r.poll(tor("A", true))
	r.s.learnTrackers(context.Background(), hostsFail{errors.New("down")})
	if out := buf.String(); !strings.Contains(out, "state: qBittorrent did not list trackers") {
		t.Errorf("log = %s", out)
	}
}
