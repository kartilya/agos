//go:build contract

package contract

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"testing"
)

func TestMain(m *testing.M) {
	version := os.Getenv("AGOS_RTORRENT_VERSION")
	if version == "" {
		fmt.Fprintln(os.Stderr, "set AGOS_RTORRENT_VERSION (make contract does)")
		os.Exit(2)
	}
	b, err := startBox(version)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	theBox = b
	// The container must not outlive an interrupted run.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; b.stop(); os.Exit(130) }()
	code := m.Run()
	b.stop()
	os.Exit(code)
}
