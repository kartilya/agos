package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt/fake"
)

// newRule saves a rule through the API and returns its id.
func (e *env) newRule(body string) int64 {
	e.t.Helper()
	r := e.do("POST", "/api/saved", body)
	var b savedBody
	r.json(e.t, &b)
	if r.status != 201 {
		e.t.Fatalf("saving %s: %d %s", body, r.status, r.body)
	}
	return b.ID
}

// ruleCards are the rule items on Home.
func (e *env) ruleCards() []attention.Item {
	e.t.Helper()
	var out []attention.Item
	for _, i := range e.home().Attention {
		if i.Kind == attention.KindRule {
			out = append(out, i)
		}
	}
	return out
}

type runResp struct {
	IDs     []string `json:"ids"`
	Count   int      `json:"count"`
	Skipped int      `json:"skipped"`
}

// cardFingerprint is the fingerprint on rule id's card now, "" with no card.
func (e *env) cardFingerprint(id int64) string {
	e.t.Helper()
	for _, c := range e.ruleCards() {
		if c.Rule.ID == id {
			return c.Rule.Fingerprint
		}
	}
	return ""
}

// runRule runs the rule on the list its card shows now.
func (e *env) runRule(id int64) (*resp, runResp) {
	e.t.Helper()
	return e.runRuleWith(id, e.cardFingerprint(id))
}

// runRuleWith posts a run with fingerprint fp and waits for every action it
// queued.
func (e *env) runRuleWith(id int64, fp string) (*resp, runResp) {
	e.t.Helper()
	r := e.do("POST", "/api/rules/"+formatInt(id)+"/run", map[string]any{"fingerprint": fp})
	var out runResp
	if r.status == 202 {
		r.json(e.t, &out)
		for _, a := range out.IDs {
			if u := e.waitDone(a); u.State != queue.StateDone {
				e.t.Errorf("action %s: %+v", a, u)
			}
		}
	}
	return r, out
}

func (e *env) inFake(hash string) bool {
	_, ok := e.fake.Torrent(hash)
	return ok
}

func TestRuleCardAppearsAndCounts(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	a, b := tvTorrent("A1", "TV", 22), tvTorrent("A2", "TV", 30)
	b.Size, b.Done = 250, 250
	e.add(a, b, tvTorrent("A3", "TV", 1))
	id := e.newRule(oldTV)
	e.newRule(`{"name":"Off","sentence":{"label":"TV","state":"any"},"action":"stop","enabled":false}`)
	e.newRule(`{"name":"Just a filter","sentence":{"label":"TV","state":"any"},"action":""}`)
	e.newRule(`{"name":"Nothing","sentence":{"label":"Movies","state":"any"},"action":"stop"}`)

	cards := e.ruleCards()
	if len(cards) != 1 {
		t.Fatalf("cards = %+v", cards)
	}
	c := cards[0]
	if c.Name != "Old TV" || c.Hash != "" || c.Reason != "2 TV torrents that finished more than 3 weeks ago" ||
		strings.Join(c.Actions, ",") != "runRule" || c.Since != clockNow {
		t.Errorf("card = %+v", c)
	}
	if c.Rule == nil || c.Rule.ID != id || c.Rule.Count != 2 || c.Rule.Size != 350 || c.Rule.Action != "removeData" {
		t.Errorf("rule = %+v", c.Rule)
	}

	// One match says "torrent".
	e.fake.Remove("A2")
	e.store.Poll(context.Background())
	if cards := e.ruleCards(); len(cards) != 1 || cards[0].Reason != "1 TV torrent that finished more than 3 weeks ago" {
		t.Errorf("one match: %+v", cards)
	}
}

func TestRuleReasonWording(t *testing.T) {
	tv := "TV"
	none := ""
	for _, c := range []struct {
		n     int
		text  string
		label *string
		want  string
	}{
		{2, "TV torrents that finished more than 3 weeks ago", &tv, "2 TV torrents that finished more than 3 weeks ago"},
		{1, "Torrents that have finished", nil, "1 torrent that has finished"},
		{1, "Torrents that are seeding, finished more than 3 weeks ago", nil, "1 torrent that is seeding, finished more than 3 weeks ago"},
		{3, "Torrents with no label that are stopped", &none, "3 torrents with no label that are stopped"},
		{1, "TV torrents that have a problem", &tv, "1 TV torrent that has a problem"},
	} {
		if got := ruleReason(c.n, c.text, c.label); got != c.want {
			t.Errorf("ruleReason(%d, %q) = %q, want %q", c.n, c.text, got, c.want)
		}
	}
}

func TestRunRefusesWhenTheSetShrank(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("R1", "TV", 22), tvTorrent("R2", "TV", 22), tvTorrent("R3", "TV", 22))
	id := e.newRule(oldTV)
	if c := e.ruleCards(); len(c) != 1 || c[0].Rule.Count != 3 {
		t.Fatalf("cards = %+v", c)
	}
	seen := e.cardFingerprint(id)
	// Relabelled after the card was drawn: the card's list is no longer the
	// rule's, so the click is refused and nothing is touched.
	e.fake.Set("R2", func(x *fake.T) { x.Custom["1"] = "Keep" })
	e.store.Poll(context.Background())
	noTraffic := e.noQueueTraffic()
	r, _ := e.runRuleWith(id, seen)
	noTraffic()
	if r.status != 409 || r.errText(t) != "The list changed. Look again." {
		t.Fatalf("stale run: %d %s", r.status, r.body)
	}
	if !e.inFake("R1") || !e.inFake("R2") || !e.inFake("R3") {
		t.Fatal("a stale run removed something")
	}

	// Looking again shows two, and running that acts on those two only.
	r, out := e.runRule(id)
	if r.status != 202 || out.Count != 2 || out.Skipped != 0 || len(out.IDs) != 2 {
		t.Fatalf("run: %d %s", r.status, r.body)
	}
	if e.inFake("R1") || e.inFake("R3") || !e.inFake("R2") {
		t.Errorf("after the run: R1 %v R2 %v R3 %v", e.inFake("R1"), e.inFake("R2"), e.inFake("R3"))
	}
}

func TestRunRefusesWhenTheSetGrew(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("G1", "TV", 22), tvTorrent("G2", "TV", 22))
	id := e.newRule(oldTV)
	seen := e.cardFingerprint(id)
	if seen == "" {
		t.Fatal("the card has no fingerprint")
	}
	// A third torrent crosses the 3-week line after the card showed two.
	e.add(tvTorrent("G3", "TV", 22))
	noTraffic := e.noQueueTraffic()
	r, _ := e.runRuleWith(id, seen)
	noTraffic()
	if r.status != 409 || r.errText(t) != "The list changed. Look again." {
		t.Fatalf("stale run: %d %s", r.status, r.body)
	}
	for _, h := range []string{"G1", "G2", "G3"} {
		if !e.inFake(h) {
			t.Errorf("%s was removed by a stale run", h)
		}
	}
}

func TestRunNeedsAFingerprint(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("N1", "TV", 22))
	id := e.newRule(oldTV)
	path := "/api/rules/" + formatInt(id) + "/run"
	for _, body := range []any{nil, map[string]any{}, map[string]any{"fingerprint": ""}} {
		noTraffic := e.noQueueTraffic()
		r := e.do("POST", path, body)
		noTraffic()
		if r.status != 400 || r.errText(t) != "Look at the rule again before you act on it." {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
	}
	if !e.inFake("N1") {
		t.Error("removed without a fingerprint")
	}
}

func TestRunSkipsMovingAndRefused(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.fake.FS.Mount("/data", 1)
	e.fake.FS.Mount("/vault", 2)
	e.fake.FS.SetDisk("/vault", 1000000, 900000)
	e.fake.FS.MkdirAll("/vault/Keep")
	e.fake.FS.WriteFile("/data/dl/M1", 100)
	e.add(tvTorrent("M1", "TV", 22), tvTorrent("M2", "TV", 22), tvTorrent("M3", "TV", 22))
	id := e.newRule(oldTV)

	seen, release := make(chan struct{}), make(chan struct{})
	e.fake.FS.SetCopyHook(func(src, dst string) error { close(seen); <-release; return nil })
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	if r := e.do("POST", "/api/actions", map[string]any{"kind": "moveTo", "hashes": []string{"M1"}, "dir": "/vault/Keep"}); r.status != 202 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	<-seen

	// M1's move is in the queue, so the card leaves it out and the run never
	// reaches it (the mover check still guards a move the queue doesn't name).
	if c := e.ruleCards(); len(c) != 1 || c[0].Rule.Count != 2 {
		t.Fatalf("card while M1 moves: %+v", c)
	}
	r, out := e.runRule(id)
	if r.status != 202 || out.Count != 2 || out.Skipped != 0 {
		t.Fatalf("run: %d %s", r.status, r.body)
	}
	if !e.inFake("M1") || e.inFake("M2") || e.inFake("M3") {
		t.Errorf("after the run: M1 %v M2 %v M3 %v", e.inFake("M1"), e.inFake("M2"), e.inFake("M3"))
	}
	close(release)
	e.settle()
}

func TestRunSkipsARefusedRemoval(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	// Two torrents that keep files in one folder: deleting either's files is
	// refused, so neither is queued.
	a, b := tvTorrent("S1", "TV", 22), tvTorrent("S2", "TV", 22)
	a.BasePath, b.BasePath = "/data/dl/shared", "/data/dl/shared"
	a.Name, b.Name = "shared", "shared"
	e.add(a, b, tvTorrent("S3", "TV", 22))
	id := e.newRule(oldTV)
	r, out := e.runRule(id)
	if r.status != 202 || out.Count != 1 || out.Skipped != 2 {
		t.Fatalf("run: %d %s", r.status, r.body)
	}
	if !e.inFake("S1") || !e.inFake("S2") || e.inFake("S3") {
		t.Errorf("after the run: S1 %v S2 %v S3 %v", e.inFake("S1"), e.inFake("S2"), e.inFake("S3"))
	}
}

func TestTwoRulesOneTorrent(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("T1", "TV", 22), tvTorrent("T2", "TV", 1))
	a := e.newRule(oldTV)
	b := e.newRule(`{"name":"All TV","sentence":{"label":"TV","state":"finished"},"action":"remove"}`)
	count := func() map[int64]int {
		out := map[int64]int{}
		for _, c := range e.ruleCards() {
			out[c.Rule.ID] = c.Rule.Count
		}
		return out
	}
	if got := count(); got[a] != 1 || got[b] != 2 {
		t.Fatalf("before: %v", got)
	}
	if r, out := e.runRule(a); r.status != 202 || out.Count != 1 {
		t.Fatalf("run A: %d %s", r.status, r.body)
	}
	e.store.Poll(context.Background())
	if got := count(); got[a] != 0 || got[b] != 1 {
		t.Fatalf("after A: %v", got)
	}
	if r, out := e.runRule(b); r.status != 202 || out.Count != 1 || out.Skipped != 0 {
		t.Fatalf("run B: %d %s", r.status, r.body)
	}
	if e.inFake("T1") || e.inFake("T2") {
		t.Error("a torrent survived both rules")
	}
}

func TestRunWritesActivityWithRuleName(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("W1", "TV", 22), tvTorrent("W2", "Films", 22), tvTorrent("W3", "Old", 22))
	e.runRule(e.newRule(oldTV))
	e.runRule(e.newRule(`{"name":"Films","sentence":{"label":"Films","state":"any"},"action":"remove"}`))
	e.runRule(e.newRule(`{"name":"Pause old","sentence":{"label":"Old","state":"any"},"action":"stop"}`))

	details := map[string]string{}
	for _, kind := range []string{"removed", "stopped"} {
		for _, a := range e.activity(kind) {
			details[a.Hash] = a.Kind + ": " + a.Detail
		}
	}
	want := map[string]string{
		"W1": `removed: files deleted, by the rule "Old TV"`,
		"W2": `removed: files kept, by the rule "Films"`,
		"W3": `stopped: by the rule "Pause old"`,
	}
	for h, w := range want {
		if details[h] != w {
			t.Errorf("%s: %q, want %q", h, details[h], w)
		}
	}
}

func TestSnoozeHidesUntilSetChanges(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("Z1", "TV", 22))
	id := e.newRule(oldTV)
	if len(e.ruleCards()) != 1 {
		t.Fatal("no card")
	}
	snooze := func(fp string) *resp {
		return e.do("POST", "/api/rules/"+formatInt(id)+"/snooze", map[string]any{"fingerprint": fp})
	}
	if r := e.do("POST", "/api/rules/"+formatInt(id)+"/snooze", nil); r.status != 400 || r.errText(t) != "Look at the rule again before you act on it." {
		t.Errorf("snooze without a fingerprint: %d %s", r.status, r.body)
	}
	if r := snooze("stale"); r.status != 409 || r.errText(t) != "The list changed. Look again." {
		t.Errorf("stale snooze: %d %s", r.status, r.body)
	}
	if row, _, _ := e.db.GetSaved(id); row.Snoozed != "" {
		t.Errorf("a refused snooze stored %q", row.Snoozed)
	}
	if r := snooze(e.cardFingerprint(id)); r.status != 204 {
		t.Fatalf("snooze: %d %s", r.status, r.body)
	}
	if c := e.ruleCards(); len(c) != 0 {
		t.Fatalf("snoozed card still shown: %+v", c)
	}
	e.add(tvTorrent("Z2", "TV", 25))
	c := e.ruleCards()
	if len(c) != 1 || c[0].Rule.Count != 2 {
		t.Errorf("after a new match: %+v", c)
	}
	if r := e.do("POST", "/api/rules/999/snooze", map[string]any{"fingerprint": "x"}); r.status != 404 || r.errText(t) != "That rule no longer exists." {
		t.Errorf("unknown snooze: %d %s", r.status, r.body)
	}
}

func TestRunRefusals(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	x := tvTorrent("X1", "TV", 22)
	e.add(x)
	filter := e.newRule(`{"name":"Filter","sentence":{"label":"TV","state":"any"},"action":""}`)
	off := e.newRule(`{"name":"Off","sentence":{"label":"TV","state":"any"},"action":"stop","enabled":false}`)
	none := e.newRule(`{"name":"None","sentence":{"label":"Nope","state":"any"},"action":"stop"}`)
	for _, c := range []struct {
		path   string
		status int
		err    string
	}{
		{"/api/rules/999/run", 404, "That rule no longer exists."},
		{"/api/rules/abc/run", 404, "That rule no longer exists."},
		{"/api/rules/" + formatInt(filter) + "/run", 404, "That rule no longer exists."},
		{"/api/rules/" + formatInt(off) + "/run", 409, "That rule is switched off."},
	} {
		noTraffic := e.noQueueTraffic()
		r := e.do("POST", c.path, nil)
		noTraffic()
		if r.status != c.status || r.errText(t) != c.err {
			t.Errorf("%s: %d %s", c.path, r.status, r.body)
		}
	}
	// A rule that matches nothing has no card, so any fingerprint is stale.
	if r, _ := e.runRuleWith(none, "x"); r.status != 409 || r.errText(t) != "The list changed. Look again." {
		t.Errorf("no matches: %d %s", r.status, r.body)
	}

	stop := e.newRule(`{"name":"Stop TV","sentence":{"label":"TV","state":"any"},"action":"stop"}`)
	r, out := e.runRule(stop)
	if r.status != 202 || out.Count != 1 {
		t.Fatalf("stop run: %d %s", r.status, r.body)
	}
	got, ok := e.fake.Torrent("X1")
	if !ok || got.Active {
		t.Errorf("stop rule: still there %v, active %v", ok, got.Active)
	}
}

func TestHeldTorrentsAreNeverPicked(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.do("PUT", "/api/settings", map[string]any{"holdLabel": "Keep"})
	e.add(tvTorrent("H1", "keep", 22), tvTorrent("H2", "TV", 22))
	id := e.newRule(`{"name":"Finished","sentence":{"state":"finished"},"action":"removeData"}`)
	c := e.ruleCards()
	if len(c) != 1 || c[0].Rule.Count != 1 || c[0].Reason != "1 torrent that has finished" {
		t.Fatalf("cards = %+v", c)
	}
	if r, out := e.runRule(id); r.status != 202 || out.Count != 1 {
		t.Fatalf("run: %d %s", r.status, r.body)
	}
	if !e.inFake("H1") || e.inFake("H2") {
		t.Errorf("held %v, other %v", e.inFake("H1"), e.inFake("H2"))
	}
}

func TestCardSaysWhatTheClickBuys(t *testing.T) {
	var disks stubDisks
	e := newEnv(t, func(d *Deps) { d.Disks = &disks })
	e.signIn()
	disks.list = []attention.Disk{{Path: "/data/dl", Paths: []string{"/data/dl"}, Total: 1000, Free: 100, CheckedAt: e.clock.Now().Unix()}}
	e.add(tvTorrent("D1", "TV", 22), tvTorrent("D2", "TV", 22))
	del := e.newRule(oldTV)
	stop := e.newRule(`{"name":"Stop TV","sentence":{"label":"TV","state":"any"},"action":"stop"}`)
	got := map[int64]attention.RuleInfo{}
	for _, c := range e.ruleCards() {
		got[c.Rule.ID] = *c.Rule
	}
	if d := got[del]; d.DiskFrom != 90 || d.DiskTo != 70 {
		t.Errorf("removeData rule: %+v", d)
	}
	if s := got[stop]; s.Count != 2 || s.DiskFrom != 0 || s.DiskTo != 0 {
		t.Errorf("stop rule: %+v", s)
	}
}

func TestRunRefusesWhenTheActionChanged(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("C1", "TV", 22), tvTorrent("C2", "TV", 22))
	stopTV := `{"name":"Old TV","sentence":{"label":"TV","state":"finished","age":{"clock":"finished","op":"more","n":3,"unit":"weeks"}},"action":"stop"}`
	id := e.newRule(stopTV)
	seen := e.cardFingerprint(id)
	if seen == "" {
		t.Fatal("no card")
	}
	// In another tab the rule now deletes files. The card said "Stop", so its
	// click must not delete anything.
	if r := e.do("PUT", "/api/saved/"+formatInt(id), oldTV); r.status != 200 {
		t.Fatalf("edit: %d %s", r.status, r.body)
	}
	noTraffic := e.noQueueTraffic()
	r, _ := e.runRuleWith(id, seen)
	noTraffic()
	if r.status != 409 || r.errText(t) != "The list changed. Look again." {
		t.Fatalf("run after the action changed: %d %s", r.status, r.body)
	}
	if !e.inFake("C1") || !e.inFake("C2") {
		t.Fatal("a run with the old action's card removed something")
	}
	if r := e.do("POST", "/api/rules/"+formatInt(id)+"/snooze", map[string]any{"fingerprint": seen}); r.status != 409 {
		t.Errorf("snooze with the old action's card: %d %s", r.status, r.body)
	}
	if fp := e.cardFingerprint(id); fp == "" || fp == seen {
		t.Errorf("the card's fingerprint did not change with the action: %q", fp)
	}
}

func TestSnoozedCardReturnsWhenTheActionChanges(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("D1", "TV", 22))
	id := e.newRule(oldTV)
	if r := e.do("POST", "/api/rules/"+formatInt(id)+"/snooze", map[string]any{"fingerprint": e.cardFingerprint(id)}); r.status != 204 {
		t.Fatalf("snooze: %d %s", r.status, r.body)
	}
	if len(e.ruleCards()) != 0 {
		t.Fatal("snoozed card shown")
	}
	// The snooze stays through a rename and an off-and-on.
	renamed := strings.Replace(oldTV, `"Old TV"`, `"Older TV"`, 1)
	if r := e.do("PUT", "/api/saved/"+formatInt(id), renamed); r.status != 200 {
		t.Fatalf("rename: %d %s", r.status, r.body)
	}
	off := strings.TrimSuffix(renamed, "}") + `,"enabled":false}`
	if r := e.do("PUT", "/api/saved/"+formatInt(id), off); r.status != 200 {
		t.Fatalf("switch off: %d %s", r.status, r.body)
	}
	if r := e.do("PUT", "/api/saved/"+formatInt(id), renamed); r.status != 200 {
		t.Fatalf("switch on: %d %s", r.status, r.body)
	}
	if c := e.ruleCards(); len(c) != 0 {
		t.Fatalf("a rename or toggle undid Not now: %+v", c)
	}
	// A new action is a new card.
	if r := e.do("PUT", "/api/saved/"+formatInt(id), strings.Replace(renamed, `"removeData"`, `"stop"`, 1)); r.status != 200 {
		t.Fatalf("edit action: %d %s", r.status, r.body)
	}
	if c := e.ruleCards(); len(c) != 1 || c[0].Rule.Action != "stop" {
		t.Errorf("after the action changed: %+v", c)
	}
}

func TestSnoozeClearsWhenTheSentenceChanges(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("E1", "TV", 22))
	id := e.newRule(oldTV)
	if r := e.do("POST", "/api/rules/"+formatInt(id)+"/snooze", map[string]any{"fingerprint": e.cardFingerprint(id)}); r.status != 204 {
		t.Fatalf("snooze: %d %s", r.status, r.body)
	}
	if r := e.do("PUT", "/api/saved/"+formatInt(id), strings.Replace(oldTV, `"n":3`, `"n":2`, 1)); r.status != 200 {
		t.Fatalf("edit: %d %s", r.status, r.body)
	}
	if row, _, _ := e.db.GetSaved(id); row.Snoozed != "" {
		t.Errorf("a new sentence kept the snooze %q", row.Snoozed)
	}
}

// block holds the queue on an action until the returned func is called, so
// what is queued behind it stays pending.
func (e *env) block() func() {
	e.t.Helper()
	started, release := make(chan struct{}), make(chan struct{})
	e.queue.Enqueue(queue.Action{Kind: "test", Label: "Hold the queue", Do: func(ctx context.Context) error {
		close(started)
		<-release
		return nil
	}})
	<-started
	once := false
	free := func() {
		if !once {
			once = true
			close(release)
		}
	}
	e.t.Cleanup(free)
	return free
}

func TestQueuedTorrentsLeaveTheCard(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("Q1", "TV", 22), tvTorrent("Q2", "TV", 22))
	id := e.newRule(oldTV)
	free := e.block()
	r := e.do("POST", "/api/rules/"+formatInt(id)+"/run", map[string]any{"fingerprint": e.cardFingerprint(id)})
	var out runResp
	r.json(t, &out)
	if r.status != 202 || out.Count != 2 {
		t.Fatalf("run: %d %s", r.status, r.body)
	}
	// Both removals wait in the queue: the card no longer counts them.
	if c := e.ruleCards(); len(c) != 0 {
		t.Fatalf("card while its removals are queued: %+v", c[0].Rule)
	}
	// A third torrent crosses the line. The card counts it alone, and running
	// it queues only that one.
	e.add(tvTorrent("Q3", "TV", 22))
	c := e.ruleCards()
	if len(c) != 1 || c[0].Rule.Count != 1 || c[0].Rule.Size != 100 {
		t.Fatalf("card with one new match: %+v", c)
	}
	pending := len(e.queue.Pending())
	r = e.do("POST", "/api/rules/"+formatInt(id)+"/run", map[string]any{"fingerprint": c[0].Rule.Fingerprint})
	r.json(t, &out)
	if r.status != 202 || out.Count != 1 || out.Skipped != 0 {
		t.Fatalf("second run: %d %s", r.status, r.body)
	}
	if n := len(e.queue.Pending()); n != pending+1 {
		t.Errorf("second run queued %d actions, want 1", n-pending)
	}
	for _, u := range e.queue.Pending() {
		if u.Kind != "test" && u.Hash != "Q1" && u.Hash != "Q2" && u.Hash != "Q3" {
			t.Errorf("unexpected action %+v", u)
		}
	}
	free()
	e.settle()
	for _, h := range []string{"Q1", "Q2", "Q3"} {
		if e.inFake(h) {
			t.Errorf("%s survived", h)
		}
	}
}

func TestRunWhileRtorrentIsSilent(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(tvTorrent("V1", "TV", 22))
	id := e.newRule(oldTV)
	seen := e.cardFingerprint(id)
	e.fake.Stall(3 * time.Second)
	e.store.Poll(context.Background())
	noTraffic := e.noQueueTraffic()
	r, _ := e.runRuleWith(id, seen)
	noTraffic()
	if r.status != 503 || r.errText(t) != "rtorrent hasn't answered, so nothing was done." {
		t.Errorf("run while rtorrent is silent: %d %s", r.status, r.body)
	}
}
