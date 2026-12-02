package api

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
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

const qbitHash = "AABBCCDDEEFF00112233445566778899AABBCCDD"

// qbitEnv is a server over a fake qBittorrent. Like main with qBittorrent, it
// has no mover, no disk source and no stuck-check watcher.
type qbitEnv struct {
	*env
	fake   *qfake.Server
	client *qbit.Client
	deps   Deps
	server *server
}

func newQbitEnv(t *testing.T, mods ...func(*Deps)) *qbitEnv {
	t.Helper()
	return newQbitEnvWith(t, nil, mods...)
}

// newQbitEnvWith is newQbitEnv with a chance to set the fake up before the
// first poll, such as making its version unreadable.
func newQbitEnvWith(t *testing.T, pre func(*qfake.Server), mods ...func(*Deps)) *qbitEnv {
	t.Helper()
	auth.BcryptCost = bcrypt.MinCost
	f := qfake.New("2.9.3")
	t.Cleanup(f.Close)
	if pre != nil {
		pre(f)
	}
	f.Add(qfake.Torrent{Hash: qbitHash, Name: "Example.S01E01", State: "pausedUP", Category: "TV", Progress: 1, Size: 100, SavePath: "/dl", AddedOn: 1_600_000_000, CompletionOn: 1_650_000_000})
	c, err := qbit.New(qbit.Config{BaseURL: f.URL(), Timeout: 300 * time.Millisecond})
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
	svc := auth.New(d, clk.Now)
	deps := Deps{
		Store: store, Queue: q, Client: c, DB: d, Auth: svc,
		Static: fstest.MapFS{"index.html": {Data: []byte("<html>index</html>")}},
		Clock:  clk.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		KeepAlive: time.Hour, DetailTimeout: 100 * time.Millisecond,
	}
	for _, m := range mods {
		m(&deps)
	}
	h := New(deps)
	e := &env{t: t, db: d, store: store, queue: q, auth: svc, clock: clk, srv: httptest.NewServer(h)}
	t.Cleanup(func() {
		e.srv.Close()
		cancel()
		<-done
		d.Close()
	})
	store.Poll(context.Background())
	return &qbitEnv{env: e, fake: f, client: c, deps: deps, server: h.(*server)}
}
