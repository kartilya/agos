// Command fakert is a stand-in for rtorrent, for trying Agos without one. It
// serves made-up torrents over SCGI (a unix socket or a tcp address) and can
// misbehave on purpose: freeze, lose replies, refuse connections, restart.
//
//	fakert --count 6000 --listen unix:/tmp/fakert.sock --stall-every 2m --stall-for 45s
//
// Send it SIGUSR1 to freeze it at once (for --stall-for).
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"getagos.app/agos/internal/rt/fake"
)

type config struct {
	count      int
	seed       int64
	network    string
	address    string
	stallEvery time.Duration
	stallFor   time.Duration
	drops      map[string]int
	refuseEv   time.Duration
	refuseFor  time.Duration
	restartEv  time.Duration
	loseState  bool
	slow       time.Duration
}

func parseConfig(args []string) (config, error) {
	fl := flag.NewFlagSet("fakert", flag.ContinueOnError)
	count := fl.Int("count", 6000, "how many torrents to make")
	seed := fl.Int64("seed", 1, "the same seed makes the same torrents")
	listen := fl.String("listen", "unix:/tmp/fakert.sock", "where to listen: unix:/path or tcp:host:port")
	stallEvery := fl.Duration("stall-every", 0, "freeze this often (0 = never), like rtorrent saving its session")
	stallFor := fl.Duration("stall-for", 45*time.Second, "how long each freeze lasts")
	drop := fl.String("drop-reply", "", "method=count[,method=count]: run the next calls of a method, then never answer (the change is made, the reply is lost)")
	refuseEv := fl.Duration("refuse-every", 0, "refuse connections this often (0 = never)")
	refuseFor := fl.Duration("refuse-for", 20*time.Second, "how long each refusal lasts")
	restartEv := fl.Duration("restart-every", 0, "restart this often (0 = never); torrents are kept unless --lose-state")
	lose := fl.Bool("lose-state", false, "a restart forgets every torrent (the files stay)")
	slow := fl.Duration("slow", 0, "delay every reply by this long")
	if err := fl.Parse(args); err != nil {
		return config{}, err
	}
	network, address, ok := strings.Cut(*listen, ":")
	if !ok || address == "" || (network != "unix" && network != "tcp") {
		return config{}, errors.New("--listen is unix:/path or tcp:host:port")
	}
	if *count < 0 {
		return config{}, errors.New("--count can't be negative")
	}
	c := config{count: *count, seed: *seed, network: network, address: address, stallEvery: *stallEvery,
		stallFor: *stallFor, drops: map[string]int{}, refuseEv: *refuseEv, refuseFor: *refuseFor,
		restartEv: *restartEv, loseState: *lose, slow: *slow}
	if *drop != "" {
		for _, part := range strings.Split(*drop, ",") {
			m, n, ok := strings.Cut(part, "=")
			k, err := strconv.Atoi(n)
			if !ok || m == "" || err != nil || k < 1 {
				return config{}, fmt.Errorf("--drop-reply %q: want method=count, such as d.start=1", part)
			}
			c.drops[m] = k
		}
	}
	return c, nil
}

func every(d time.Duration, fn func()) {
	if d <= 0 {
		return
	}
	go func() {
		for range time.Tick(d) {
			fn()
		}
	}()
}

// startServer makes the torrents first and only then starts accepting, so the
// first call a client makes already sees all cfg.count of them.
func startServer(cfg config) (*fake.Server, error) {
	return fake.Start(cfg.network, cfg.address, fake.WithSetup(func(s *fake.Server) {
		fake.Generate(s, cfg.count, cfg.seed)
		for m, n := range cfg.drops {
			s.DropReply(m, n, false)
		}
		s.SlowReplies(cfg.slow)
	}))
}

func main() {
	cfg, err := parseConfig(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakert:", err)
		os.Exit(2)
	}
	srv, err := startServer(cfg)
	if err != nil {
		log.Fatalf("fakert: %v", err)
	}
	defer srv.Close()
	log.Printf("fakert: %d torrents on %s:%s", cfg.count, cfg.network, cfg.address)

	every(time.Second, func() { fake.Tick(srv, time.Second) })
	every(cfg.stallEvery, func() { log.Printf("fakert: frozen for %v", cfg.stallFor); srv.Stall(cfg.stallFor) })
	every(cfg.refuseEv, func() {
		log.Printf("fakert: refusing connections for %v", cfg.refuseFor)
		srv.RefuseFor(cfg.refuseFor, true)
	})
	every(cfg.restartEv, func() {
		log.Printf("fakert: restarting (keep torrents: %v)", !cfg.loseState)
		srv.Restart(!cfg.loseState)
	})

	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGUSR1)
	for s := range sig {
		if s == syscall.SIGUSR1 {
			log.Printf("fakert: frozen for %v", cfg.stallFor)
			srv.Stall(cfg.stallFor)
			continue
		}
		return
	}
}
