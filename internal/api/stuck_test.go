package api

import (
	"strings"
	"sync"
	"testing"

	"getagos.app/agos/internal/unstick"
)

type stubStuck struct {
	mu      sync.Mutex
	list    []unstick.Stuck
	retried []string
}

func (s *stubStuck) GivenUp() []unstick.Stuck {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]unstick.Stuck(nil), s.list...)
}

func (s *stubStuck) Retry(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.list {
		if c.Hash == hash {
			s.list = append(s.list[:i], s.list[i+1:]...)
			s.retried = append(s.retried, hash)
			return true
		}
	}
	return false
}

func TestACheckAgosGaveUpOnIsWaitingForYou(t *testing.T) {
	stuck := &stubStuck{}
	e := newEnv(t, func(d *Deps) { d.Stuck = stuck })
	e.signIn()
	now := e.clock.Now().Unix()
	e.add(torrent("S1", "Batwheels.S03"), torrent("OK", "fine.mkv"))
	stuck.list = []unstick.Stuck{{Hash: "S1", Since: now - 60}, {Hash: "GONE", Since: now - 90}}

	h := e.home()
	if len(h.Attention) != 1 {
		t.Fatalf("attention = %+v, want one card: a torrent no longer in rtorrent has none", h.Attention)
	}
	c := h.Attention[0]
	if c.Kind != "check_stuck" || c.Hash != "S1" || c.Name != "Batwheels.S03" || c.Since != now-60 {
		t.Errorf("card = %+v", c)
	}
	if strings.Join(c.Actions, ",") != "recheck,remove" || !strings.Contains(c.Reason, "3 times") {
		t.Errorf("actions %v, reason %q", c.Actions, c.Reason)
	}
}

func TestCheckingAGivenUpTorrentAgainGoesThroughTheWatcher(t *testing.T) {
	stuck := &stubStuck{list: []unstick.Stuck{{Hash: "S1", Since: 1}}}
	e := newEnv(t, func(d *Deps) { d.Stuck = stuck })
	e.signIn()
	e.add(torrent("S1", "Batwheels.S03"), torrent("H2", "Other"))

	e.postAction(map[string]any{"kind": "recheck", "hashes": []string{"S1", "H2"}})
	if strings.Join(stuck.retried, ",") != "S1" {
		t.Errorf("retried = %v, want S1 only", stuck.retried)
	}
	if got, _ := e.fake.Torrent("S1"); got.Hashing {
		t.Error("S1 was sent a plain check as well as the watcher's restart")
	}
	if got, _ := e.fake.Torrent("H2"); !got.Hashing {
		t.Error("H2, which is not stuck, was not checked")
	}
	if h := e.home(); len(h.Attention) != 0 {
		t.Errorf("the card stayed after the retry: %+v", h.Attention)
	}
}
