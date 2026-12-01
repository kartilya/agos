package state

import (
	"context"
	"testing"

	"getagos.app/agos/internal/client"
)

// gated is a lister that holds each List until released, so a test can act
// while a poll is in flight.
type gated struct {
	asked   chan struct{}
	release chan []client.Torrent
}

func (g *gated) List(context.Context) ([]client.Torrent, error) {
	g.asked <- struct{}{}
	return <-g.release, nil
}

func TestTouchedTorrentIsStaleUntilAListAskedForLater(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", true), tor("B", true))
	if s := r.s.Snapshot().Stale; s != nil {
		t.Fatalf("stale before any touch: %v", s)
	}
	r.s.Touch("A")
	r.s.Touch("")
	if s := r.s.Snapshot().Stale; len(s) != 1 || !s["A"] {
		t.Fatalf("after the touch: %v", s)
	}
	r.poll(tor("A", true), tor("B", true))
	if s := r.s.Snapshot().Stale; s != nil {
		t.Errorf("a list asked for after the touch left it stale: %v", s)
	}
}

func TestAPollInFlightDoesNotClearALaterTouch(t *testing.T) {
	r := newRig(t)
	r.poll(tor("A", true))
	g := &gated{asked: make(chan struct{}), release: make(chan []client.Torrent)}
	r.s.lister = g
	done := make(chan struct{})
	go func() { r.s.Poll(context.Background()); close(done) }()
	<-g.asked
	// The action finishes while rtorrent is answering a list asked for
	// before it: that list may not show the change.
	r.s.Touch("A")
	g.release <- []client.Torrent{tor("A", true)}
	<-done
	if s := r.s.Snapshot().Stale; !s["A"] {
		t.Fatalf("the in-flight poll cleared the touch: %v", s)
	}
	done = make(chan struct{})
	go func() { r.s.Poll(context.Background()); close(done) }()
	<-g.asked
	g.release <- []client.Torrent{tor("A", true)}
	<-done
	if s := r.s.Snapshot().Stale; s != nil {
		t.Errorf("the next poll kept it stale: %v", s)
	}
}
