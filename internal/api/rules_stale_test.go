package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/rt/fake"
)

type staleReply struct {
	Error   string              `json:"error"`
	Stale   bool                `json:"stale"`
	Current *attention.RuleInfo `json:"current"`
}

// card is rule id's card on Home now, nil with none.
func (e *env) card(id int64) *attention.RuleInfo {
	e.t.Helper()
	for _, c := range e.ruleCards() {
		if c.Rule.ID == id {
			return c.Rule
		}
	}
	return nil
}

// logBuf is a log sink safe to write from the server's goroutines.
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestAStaleRunAnswersWithTheCardAsItIsNow(t *testing.T) {
	logs := &logBuf{}
	e := newEnv(t, func(d *Deps) { d.Logger = slog.New(slog.NewTextHandler(logs, nil)) })
	e.signIn()
	e.add(tvTorrent("S1", "TV", 22), tvTorrent("S2", "TV", 22), tvTorrent("S3", "TV", 22))
	id := e.newRule(oldTV)
	seen := e.cardFingerprint(id)
	e.fake.Set("S2", func(x *fake.T) { x.Custom["1"] = "Keep" })
	e.store.Poll(context.Background())

	for _, path := range []string{"/run", "/snooze"} {
		r := e.do("POST", "/api/rules/"+formatInt(id)+path, map[string]any{"fingerprint": seen})
		var got staleReply
		r.json(t, &got)
		if r.status != 409 || got.Error != "The list changed. Look again." || !got.Stale {
			t.Fatalf("%s: %d %s", path, r.status, r.body)
		}
		if want := e.card(id); want == nil || !reflect.DeepEqual(got.Current, want) {
			t.Errorf("%s: current = %+v, Home's card = %+v", path, got.Current, want)
		}
		if got.Current.Count != 2 || got.Current.Action != "removeData" || got.Current.ID != id {
			t.Errorf("%s: current = %+v", path, got.Current)
		}
	}

	// One INFO line per refusal, with the fingerprints' heads and no torrent.
	var lines []string
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "list changed") {
			lines = append(lines, l)
		}
	}
	now := e.card(id).Fingerprint
	if len(lines) != 2 {
		t.Fatalf("log lines = %q", lines)
	}
	for _, l := range lines {
		for _, want := range []string{"level=INFO", "rule=" + formatInt(id), "count=2", "excluded=0", "sent=" + seen[:8], "now=" + now[:8]} {
			if !strings.Contains(l, want) {
				t.Errorf("log line %q lacks %q", l, want)
			}
		}
		if strings.Contains(l, "S1") || strings.Contains(l, seen) {
			t.Errorf("log line %q names a torrent or a whole fingerprint", l)
		}
	}

	// The card in the reply is one the server accepts.
	r := e.do("POST", "/api/rules/"+formatInt(id)+"/run", map[string]any{"fingerprint": seen})
	var got staleReply
	r.json(t, &got)
	r, out := e.runRuleWith(id, got.Current.Fingerprint)
	if r.status != 202 || out.Count != 2 {
		t.Fatalf("run with the reply's card: %d %s", r.status, r.body)
	}
	if e.inFake("S1") || e.inFake("S3") || !e.inFake("S2") {
		t.Error("the run did not act on the reply's list")
	}
}

func TestAStaleRunWithNothingLeftSaysCurrentNull(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("Z1", "TV", 22))
	id := e.newRule(oldTV)
	seen := e.cardFingerprint(id)
	e.fake.Set("Z1", func(x *fake.T) { x.Custom["1"] = "Keep" })
	e.store.Poll(context.Background())
	for _, path := range []string{"/run", "/snooze"} {
		r := e.do("POST", "/api/rules/"+formatInt(id)+path, map[string]any{"fingerprint": seen})
		var got map[string]json.RawMessage
		r.json(t, &got)
		if r.status != 409 || string(got["current"]) != "null" || string(got["stale"]) != "true" {
			t.Errorf("%s: %d %s", path, r.status, r.body)
		}
	}
}

// An action that has finished but that rtorrent's list doesn't show yet must
// not change what another rule's card offers: the card drawn before the next
// poll is the card after it.
func TestAFinishedActionDoesNotMoveACardBeforeThePoll(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	recent := tvTorrent("F3", "TV", 1)
	e.add(tvTorrent("F1", "TV", 22), tvTorrent("F2", "TV", 22), recent)
	old := e.newRule(oldTV)
	all := e.newRule(`{"name":"All TV","sentence":{"label":"TV","state":"any"},"action":"stop"}`)
	if c := e.card(all); c == nil || c.Count != 3 {
		t.Fatalf("All TV before: %+v", c)
	}
	if r, out := e.runRule(old); r.status != 202 || out.Count != 2 {
		t.Fatalf("Old TV run: %d %s", r.status, r.body)
	}
	// Both removals are done in rtorrent, and the store has not polled.
	if e.inFake("F1") || e.inFake("F2") {
		t.Fatal("the removals did not happen")
	}
	before := e.card(all)
	if before == nil || before.Count != 1 {
		t.Fatalf("All TV before the poll counts the removed torrents: %+v", before)
	}
	e.store.Poll(context.Background())
	after := e.card(all)
	if after == nil || after.Fingerprint != before.Fingerprint {
		t.Fatalf("the poll moved the card: before %+v, after %+v", before, after)
	}
	if r, out := e.runRuleWith(all, before.Fingerprint); r.status != 202 || out.Count != 1 {
		t.Fatalf("run with the card drawn before the poll: %d %s", r.status, r.body)
	}
}

// Only a removal hides a torrent until the next poll: after a stop, another
// rule's card still counts the stopped torrents, as before.
func TestOnlyARemovalHidesATorrentBeforeThePoll(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("G1", "TV", 22), tvTorrent("G2", "TV", 22), tvTorrent("G3", "TV", 1))
	stop := e.newRule(`{"name":"Stop TV","sentence":{"label":"TV","state":"any"},"action":"stop"}`)
	all := e.newRule(`{"name":"Remove TV","sentence":{"label":"TV","state":"any"},"action":"remove"}`)
	if r, out := e.runRule(stop); r.status != 202 || out.Count != 3 {
		t.Fatalf("Stop TV run: %d %s", r.status, r.body)
	}
	if c := e.card(all); c == nil || c.Count != 3 {
		t.Errorf("after a stop, before the poll: %+v, want all 3", c)
	}
}
