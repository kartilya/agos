package main

import (
	"context"
	"net"
	"testing"
	"time"

	"getagos.app/agos/internal/scgi"
)

func TestParseConfig(t *testing.T) {
	c, err := parseConfig([]string{"--count", "20", "--listen", "tcp:127.0.0.1:5000", "--drop-reply", "d.start=2,d.stop=1", "--slow", "50ms"})
	if err != nil {
		t.Fatal(err)
	}
	if c.count != 20 || c.network != "tcp" || c.address != "127.0.0.1:5000" || c.drops["d.start"] != 2 || c.drops["d.stop"] != 1 || c.slow.Milliseconds() != 50 {
		t.Errorf("%+v", c)
	}
	for _, bad := range [][]string{{"--listen", "nope"}, {"--drop-reply", "d.start"}, {"--drop-reply", "d.start=0"}, {"--count", "-1"}} {
		if _, err := parseConfig(bad); err == nil {
			t.Errorf("%v should be refused", bad)
		}
	}
}

// The first call a client makes must already see every torrent: a list that
// is still being filled while the socket accepts made a 6,000-torrent demo
// start with 2,000.
func TestFirstListCallSeesEveryTorrent(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	cfg, err := parseConfig([]string{"--count", "6000", "--listen", "tcp:" + addr})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := startServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	tr := &scgi.Transport{Network: "tcp", Address: addr, Timeout: 20 * time.Second}
	res, err := tr.Call(context.Background(), "d.multicall2", "", "main", "d.hash=")
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := res.([]any)
	if !ok || len(rows) != 6000 {
		t.Fatalf("first list call returned %T with %d rows, want 6000", res, len(rows))
	}
}
