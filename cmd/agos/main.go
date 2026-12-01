// Command agos serves the Agos interface for an rtorrent instance.
package main

import (
	// The zone database travels with the binary, so a browser's time zone is known on any host.
	_ "time/tzdata"

	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/api"
	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/feeds"
	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/limits"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/shadow"
	"getagos.app/agos/internal/state"
	"getagos.app/agos/internal/unstick"
	"getagos.app/agos/web"
)

const (
	rtTimeout       = 10 * time.Second // every rtorrent call, unless --timeout says otherwise
	headerTimeout   = 10 * time.Second
	shutdownTimeout = 5 * time.Second
	protectWait     = 2 * time.Second // how long start waits for the default folder
	protectRetry    = 5 * time.Second
	sweepWait       = 500 * time.Millisecond
	limitsEvery     = time.Minute
	limitsTimeout   = 10 * time.Second
	diskEvery       = time.Minute // how often disk space is read
)

// errHelp is returned by parseConfig when the user asked for --help.
var errHelp = errors.New("help requested")

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

// Config is the runtime configuration, from flags and AGOS_* environment.
type Config struct {
	Network string // "unix" or "tcp"
	Address string // socket path or host:port
	Listen  string
	Data    string
	Poll    time.Duration
	Timeout time.Duration // how long any one call to rtorrent may take
	Base    string        // path to serve under behind a proxy, "" or "/agos"
	Version bool
}

func parseConfig(args []string, env func(string) string) (Config, error) {
	fl := flag.NewFlagSet("agos", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	fromEnv := func(key, def string) string {
		if v := env(key); v != "" {
			return v
		}
		return def
	}
	rt := fl.String("rtorrent", env("AGOS_RTORRENT"), "rtorrent endpoint: unix:/path or tcp:host:port")
	listen := fl.String("listen", fromEnv("AGOS_LISTEN", "127.0.0.1:8177"), "address to serve on")
	data := fl.String("data", fromEnv("AGOS_DATA", "./agos-data"), "data directory")
	poll := fl.String("poll", fromEnv("AGOS_POLL", "5s"), "how often to ask rtorrent for changes")
	timeout := fl.String("timeout", fromEnv("AGOS_RT_TIMEOUT", "10s"), "how long any one call to rtorrent may take")
	base := fl.String("base", env("AGOS_BASE"), "path to serve under behind a reverse proxy, such as /agos")
	ver := fl.Bool("version", false, "print the version and exit")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, errHelp
		}
		return Config{}, err
	}
	cfg := Config{Listen: *listen, Data: *data, Version: *ver}
	if cfg.Version {
		return cfg, nil
	}
	d, err := time.ParseDuration(*poll)
	if err != nil || d <= 0 {
		return Config{}, fmt.Errorf("--poll %q is not a positive duration such as 5s", *poll)
	}
	cfg.Poll = d
	if cfg.Base, err = api.NormalizeBase(*base); err != nil {
		return Config{}, err
	}
	if cfg.Timeout, err = time.ParseDuration(*timeout); err != nil || cfg.Timeout <= 0 {
		return Config{}, fmt.Errorf("--timeout %q is not a positive duration such as 10s", *timeout)
	}
	network, address, ok := strings.Cut(*rt, ":")
	if !ok || address == "" || (network != "unix" && network != "tcp") {
		return Config{}, errors.New(`--rtorrent is required, as unix:/path/to.sock or tcp:host:port`)
	}
	if network == "tcp" {
		if err := checkHostPort(address); err != nil {
			return Config{}, fmt.Errorf("--rtorrent tcp:%s: %v; use tcp:host:port, such as tcp:127.0.0.1:5000", address, err)
		}
	}
	cfg.Network, cfg.Address = network, address
	return cfg, nil
}

func checkHostPort(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if n, err := strconv.Atoi(port); host == "" || err != nil || n < 1 || n > 65535 {
		return errors.New("it needs a host and a port number")
	}
	return nil
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: agos --rtorrent unix:/path/to.sock|tcp:host:port [options]

Options (each also reads the environment variable named after it):
  --rtorrent   rtorrent's endpoint, as unix:/path or tcp:host:port   AGOS_RTORRENT (required)
  --listen     address to serve on                                    AGOS_LISTEN (default 127.0.0.1:8177)
  --data       directory for the database                             AGOS_DATA (default ./agos-data)
  --poll       how often to ask rtorrent for changes                  AGOS_POLL (default 5s)
  --timeout    how long any one call to rtorrent may take             AGOS_RT_TIMEOUT (default 10s)
  --base       path to serve under behind a reverse proxy, such as    AGOS_BASE (default: the root, no base)
               /agos or /apps/agos. Every page and /api route then
               lives under it, and anything else answers 404. The
               proxy must pass the path on unchanged.
  --version    print the version and exit
  --help       print this text and exit
`)
}

// defaultDirer is the part of the rtorrent client that protectDefaultDir uses.
type defaultDirer interface {
	DefaultDir(ctx context.Context) (string, error)
	ProtectDefault(dir string)
}

// protectDefaultDir marks rtorrent's default download folder as one that is
// never deleted, trying every retry until rtorrent answers or ctx ends.
// afterFirst, if not nil, is called once the first try has ended, either way.
func protectDefaultDir(ctx context.Context, c defaultDirer, retry time.Duration, afterFirst func()) {
	for {
		dir, err := c.DefaultDir(ctx)
		if err == nil {
			c.ProtectDefault(dir)
		}
		if afterFirst != nil {
			afterFirst()
			afterFirst = nil
		}
		if err == nil {
			return
		}
		slog.Warn("cannot read rtorrent's default folder yet; will try again", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
	}
}

// sweeper is the part of the store that sweepAfterFirstPoll watches.
type sweeper interface {
	Snapshot() state.Snapshot
}

// sweepAfterFirstPoll waits for the first good poll of rtorrent, then asks the
// mover to tidy up after the last run and move what is waiting.
func sweepAfterFirstPoll(ctx context.Context, st sweeper, mv interface{ Sweep() }, every time.Duration) {
	for !st.Snapshot().RtOK {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
	mv.Sweep()
}

// rtorrent has every optional part, so every worker starts for it.
var (
	_ mover.RT              = (*rt.Client)(nil)
	_ client.DiskProber     = (*rt.Client)(nil)
	_ client.Restartable    = (*rt.Client)(nil)
	_ client.CheckRestarter = (*rt.Client)(nil)
	_ client.TrackerToggler = (*rt.Client)(nil)
	_ limits.RT             = (*rt.Client)(nil)
	_ unstick.RT            = (*rt.Client)(nil)
)

// run serves until ctx ends, then shuts down in order: stop taking requests
// (ending event streams), then stop the poller and the queue.
func run(ctx context.Context, cfg Config, ln net.Listener, logger *slog.Logger) error {
	static, err := web.FS()
	if err != nil {
		return err
	}
	database, err := db.Open(filepath.Join(cfg.Data, "agos.db"))
	if err != nil {
		return fmt.Errorf("opening the database: %w", err)
	}
	defer database.Close()

	if cfg.Timeout <= 0 {
		cfg.Timeout = rtTimeout
	}
	rtc := rt.New(&scgi.Transport{Network: cfg.Network, Address: cfg.Address, Timeout: cfg.Timeout})
	// Everything but the rtorrent set-up below talks to c, and starts a worker
	// only if c has what it needs.
	var c client.Client = rtc
	store := state.New(c, database, time.Now)
	// A removal with data judges from the current list whether another torrent
	// keeps files in the same folder.
	rtc.SetLister(func() []client.Torrent { return store.Snapshot().Torrents })
	q := queue.New(queue.RealClock{})
	// A torrent a removal took out is stale in the list until the next poll.
	q.OnDone(api.MarkRemovedStale(store))
	var mv *mover.Mover
	if mc, ok := c.(mover.RT); ok { // client.FS and the core calls
		mv = mover.New(mc, store, q, database)
		store.OnFinished(mv.HandleFinished)
	}
	add := adder.New(adder.Config{Client: c, Queue: q, DB: database, Store: store, Logger: logger})

	// The workers outlive the HTTP server, so a request in flight when the
	// signal comes can still enqueue and read.
	workCtx, stopWork := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	defer func() { stopWork(); workers.Wait() }()
	spawn := func(fn func()) {
		workers.Add(1)
		go func() { defer workers.Done(); fn() }()
	}

	// Give rtorrent a moment to name its default folder before the poller
	// starts, but never hold the interface back for a hung one: a refused
	// connection ends the wait at once.
	firstTry := make(chan struct{})
	spawn(func() { protectDefaultDir(workCtx, rtc, protectRetry, func() { close(firstTry) }) })
	select {
	case <-firstTry:
	case <-time.After(protectWait):
		logger.Warn("rtorrent hasn't answered; serving anyway and retrying in the background")
	case <-ctx.Done():
	}
	spawn(func() { store.Run(workCtx, cfg.Poll) })
	spawn(func() { store.RunTrackers(workCtx, c, cfg.Poll) })
	spawn(func() { q.Run(workCtx) })
	// The mover's start-up sweep needs the torrent list, so it waits for the
	// first good poll.
	if mv != nil {
		spawn(func() { sweepAfterFirstPoll(workCtx, store, mv, sweepWait) })
	}

	// Disk space is read in the background, so no request waits on rtorrent
	// for it. The folders are the download folder and where the mover files to.
	var diskSource api.DiskSource // nil leaves the readings out
	if dp, ok := c.(client.DiskProber); ok {
		fs, _ := c.(client.FS)
		disks := attention.NewChecker(dp, func(ctx context.Context) []string {
			var ps []string
			if mv != nil {
				if dir := mv.DownloadDir(); dir != "" {
					ps = append(ps, dir)
				} else if fs != nil {
					if d, err := fs.DefaultDir(ctx); err == nil && d != "" {
						ps = append(ps, d)
					}
				}
				cur := mv.Settings()
				if cur.Base != "" {
					ps = append(ps, cur.Base)
				}
				labels := make([]string, 0, len(cur.Overrides))
				for l := range cur.Overrides {
					labels = append(labels, l)
				}
				sort.Strings(labels)
				for _, l := range labels {
					ps = append(ps, cur.Overrides[l])
				}
			}
			return ps
		}, func() float64 {
			v, err := strconv.ParseFloat(database.GetDefault("disk.minFreePercent", ""), 64)
			if err != nil || v < 0 || v > 50 {
				return 10
			}
			return v
		}, time.Now, cfg.Timeout)
		spawn(func() { disks.Run(workCtx, diskEvery) })
		diskSource = disks
	}

	// A season pack's file list is read in the background, only for a pack
	// that could cover an error card, so building attention never waits on
	// rtorrent. The card is sent again at the next look once it is known.
	packs := attention.NewPackCache(attention.RTPaths(c), time.Now)
	spawn(func() { packs.Run(workCtx) })

	// The follow engine ticks when the poller stored new items and every minute.
	kickFollow, followKicks := follow.Kicker()
	engine := &follow.Engine{DB: database, Add: add, Now: time.Now, Log: logger}
	spawn(func() { engine.Run(workCtx, followKicks) })
	feedPoller := &feeds.Poller{DB: database, Client: feeds.NewClient(), Now: time.Now, Kick: kickFollow, Log: logger}
	spawn(func() { feedPoller.Run(workCtx) })

	// rtorrent forgets its speed limits when it restarts; this sets them again.
	if lc, ok := c.(limits.RT); ok { // client.Restartable and the speed-limit calls
		keeper := &limits.Keeper{RT: lc, Store: database, Log: logger}
		spawn(func() { keeper.Run(workCtx, limitsEvery, limitsTimeout) })
	}

	// A hash check rtorrent queued and never ran is put back in the queue.
	var stuck api.StuckSource         // nil: nothing to retry a check through
	if uc, ok := c.(unstick.RT); ok { // client.CheckRestarter
		unsticker := &unstick.Watcher{RT: uc, List: func() []client.Torrent { return store.Snapshot().Torrents }, Log: logger}
		spawn(func() { unsticker.Run(workCtx, unstick.Every) })
		stuck = unsticker
	}

	// The shadow record is written on one background goroutine. One poll can
	// wait while the last is being recorded; later ones are dropped.
	tracker := shadow.New(database, time.Now)
	shadowKick := make(chan struct{}, 1)
	store.OnPolled(func(int, func(string) bool) { shadow.Poll(shadowKick) })
	spawn(func() {
		tracker.Run(workCtx, shadowKick, func() ([]client.Torrent, string) {
			return store.Snapshot().Torrents, api.HoldLabel(database)
		})
	})

	connCtx, endConns := context.WithCancel(context.Background())
	defer endConns()
	srv := &http.Server{
		Handler: api.New(api.Deps{
			Adder: add, Poller: feedPoller, Kick: kickFollow, Store: store, Queue: q, Client: c, Mover: mv, DB: database, Auth: auth.New(database, time.Now),
			Static: static, Clock: time.Now, Logger: logger, Disks: diskSource, Packs: packs, Stuck: stuck,
			ClientAddress: cfg.Network + ":" + cfg.Address, Base: cfg.Base,
		}),
		ReadHeaderTimeout: headerTimeout,
		BaseContext:       func(net.Listener) context.Context { return connCtx },
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	logger.Info("agos is listening", "version", version, "address", ln.Addr().String())

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	endConns() // event streams end when their request context does
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		logger.Warn("closing connections that would not finish", "err", err)
		srv.Close()
	}
	return nil
}

func main() {
	cfg, err := parseConfig(os.Args[1:], os.Getenv)
	if errors.Is(err, errHelp) {
		printUsage(os.Stdout)
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "agos:", err)
		fmt.Fprintln(os.Stderr, "Run agos --help for usage.")
		os.Exit(2)
	}
	if cfg.Version {
		fmt.Println("agos", version)
		return
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(logger)
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		logger.Error("cannot listen", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, ln, logger); err != nil {
		logger.Error("agos stopped", "err", err)
		os.Exit(1)
	}
}
