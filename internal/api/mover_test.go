package api

import (
	"context"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/queue"
)

// settle waits until the queue has nothing pending, then refreshes the store.
func (e *env) settle() {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(e.queue.Pending()) == 0 {
			e.store.Poll(context.Background())
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	e.t.Fatalf("queue never went idle: %+v", e.queue.Pending())
}

// moverOn turns the mover on through the API, with /media as its base.
func (e *env) moverOn() {
	e.t.Helper()
	e.sameDisk()
	e.mover.Sweep()
	e.settle()
	r := e.putMover(map[string]any{"enabled": true, "base": "/media", "confirmCount": 0})
	if r.status != 200 {
		e.t.Fatalf("switching on: %d %s", r.status, r.body)
	}
	e.settle()
}

func TestLabelResponseCarriesUndoTokenAndMovesWhenOn(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.moverOn()
	e.fake.FS.MkdirAll("/media/TV")
	x := torrent("H1", "a.mkv")
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	e.add(x)

	r, ups := e.postAction(map[string]any{"kind": "label", "hashes": []string{"H1"}, "label": "TV"})
	if r.status != 202 || len(ups) != 1 || ups[0].State != queue.StateDone || ups[0].Label != "Label a.mkv" {
		t.Fatalf("%d %s %+v", r.status, r.body, ups)
	}
	var out struct {
		UndoToken  string            `json:"undoToken"`
		UndoTokens map[string]string `json:"undoTokens"`
	}
	r.json(t, &out)
	if len(out.UndoToken) < 32 || out.UndoTokens["H1"] != out.UndoToken {
		t.Fatalf("tokens: %+v", out)
	}
	if !e.fake.FS.Exists("/media/TV/a.mkv") {
		t.Fatal("not moved to the label's folder")
	}
	e.settle()

	r, ups = e.postAction(map[string]any{"kind": "undo", "token": out.UndoToken})
	if r.status != 202 || len(ups) != 1 || ups[0].State != queue.StateDone {
		t.Fatalf("undo: %d %s %+v", r.status, r.body, ups)
	}
	got, _ := e.fake.Torrent("H1")
	if got.Custom["1"] != "" || !e.fake.FS.Exists("/data/dl/a.mkv") || e.fake.FS.Exists("/media/TV/a.mkv") {
		t.Errorf("undo did not put it back: label %q", got.Custom["1"])
	}
	// The token works once.
	if r := e.do("POST", "/api/actions", map[string]any{"kind": "undo", "token": out.UndoToken}); r.status != 404 {
		t.Errorf("second undo: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/api/actions", map[string]any{"kind": "undo"}); r.status != 400 {
		t.Errorf("undo without a token: %d", r.status)
	}
}

func TestLabelOfSeveralTorrentsGivesATokenEach(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "a"), torrent("H2", "b"))
	r, _ := e.postAction(map[string]any{"kind": "label", "hashes": []string{"H1", "H2"}, "label": "x"})
	var out struct {
		UndoToken  string
		UndoTokens map[string]string
	}
	r.json(t, &out)
	if len(out.UndoTokens) != 2 || out.UndoTokens["H1"] == out.UndoTokens["H2"] || out.UndoToken != "" {
		t.Errorf("%+v", out)
	}
}

func TestMoveToAction(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.fake.FS.MkdirAll("/media/Keep")
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	e.add(torrent("H1", "a.mkv"))

	for name, body := range map[string]map[string]any{
		"no dir":   {"kind": "moveTo", "hashes": []string{"H1"}},
		"relative": {"kind": "moveTo", "hashes": []string{"H1"}, "dir": "media/Keep"},
		"same":     {"kind": "moveTo", "hashes": []string{"H1"}, "dir": "/data/dl"},
	} {
		noTraffic := e.noQueueTraffic()
		if r := e.do("POST", "/api/actions", body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
		noTraffic()
	}
	r, ups := e.postAction(map[string]any{"kind": "moveTo", "hashes": []string{"H1"}, "dir": "/media/Keep"})
	if r.status != 202 || len(ups) != 1 || ups[0].State != queue.StateDone {
		t.Fatalf("%d %s %+v", r.status, r.body, ups)
	}
	if !e.fake.FS.Exists("/media/Keep/a.mkv") {
		t.Error("not moved")
	}
}

func TestActionsOnATorrentBeingMovedAreRefused(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.fake.FS.Mount("/data", 1)
	e.fake.FS.Mount("/vault", 2)
	e.fake.FS.SetDisk("/vault", 1000000, 900000)
	e.fake.FS.MkdirAll("/vault/Keep")
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	e.add(torrent("H1", "a.mkv"))
	seen, release := make(chan struct{}), make(chan struct{})
	e.fake.FS.SetCopyHook(func(src, dst string) error { close(seen); <-release; return nil })
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	if r := e.do("POST", "/api/actions", map[string]any{"kind": "moveTo", "hashes": []string{"H1"}, "dir": "/vault/Keep"}); r.status != 202 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	<-seen
	for _, body := range []map[string]any{
		{"kind": "remove", "hashes": []string{"H1"}},
		{"kind": "remove", "hashes": []string{"H1"}, "withData": true},
		{"kind": "label", "hashes": []string{"H1"}, "label": "x"},
		{"kind": "stop", "hashes": []string{"H1"}},
		{"kind": "start", "hashes": []string{"H1"}},
		{"kind": "recheck", "hashes": []string{"H1"}},
		{"kind": "moveTo", "hashes": []string{"H1"}, "dir": "/data/x"},
		{"kind": "retry", "hashes": []string{"H1"}},
	} {
		noTraffic := e.noQueueTraffic()
		r := e.do("POST", "/api/actions", body)
		noTraffic()
		if r.status != 409 || r.errText(t) != "This torrent is being moved." {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
	}
	close(release)
	e.settle()
	if r, _ := e.postAction(map[string]any{"kind": "label", "hashes": []string{"H1"}, "label": "x"}); r.status != 202 {
		t.Errorf("after the move: %d %s", r.status, r.body)
	}
}

func TestRemovingATorrentClearsItsMovingMark(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "a"))
	e.store.SetMoving("H1", true) // a mark the mover itself doesn't know about
	if _, ups := e.postAction(map[string]any{"kind": "remove", "hashes": []string{"H1"}}); len(ups) != 1 || ups[0].State != queue.StateDone {
		t.Fatalf("%+v", ups)
	}
	if got, ok := e.store.Get("H1"); ok && got.Status == client.StatusMoving {
		t.Error("the mark survived the removal")
	}
}

func TestGetAndPutMover(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.fake.FS.MkdirAll("/media/TV")
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	e.fake.FS.WriteFile("/data/dl/b.mkv", 100)
	x, y := torrent("H1", "a.mkv"), torrent("H2", "b.mkv")
	x.Custom["1"], y.Custom["1"] = "TV", "TV"
	e.add(x, y)

	if r := e.do("GET", "/api/mover", nil, anon()); r.status != 401 {
		t.Errorf("anonymous GET: %d", r.status)
	}
	type body struct {
		Enabled   bool
		Base      string
		Overrides map[string]string
		Ready     bool
		Preview   struct {
			Count int
			Bytes int64
		}
	}
	var got body
	r := e.do("GET", "/api/mover", nil)
	r.json(t, &got)
	if r.status != 200 || got.Enabled || got.Ready {
		t.Fatalf("before start-up: %d %s", r.status, r.body)
	}
	// Switching on before Agos knows the download folder is not possible.
	if r := e.putMover(map[string]any{"enabled": true, "base": "/media", "confirmCount": 0}); r.status != 503 {
		t.Errorf("not ready: %d %s", r.status, r.body)
	}
	e.mover.Sweep()
	e.settle()

	// Saving the base alone doesn't switch it on, and shows the preview.
	r = e.putMover(map[string]any{"enabled": false, "base": "/media/", "overrides": map[string]string{" Docs ": "/media/docs/"}})
	r.json(t, &got)
	if r.status != 200 || got.Enabled || got.Base != "/media" || got.Overrides["Docs"] != "/media/docs" || !got.Ready || got.Preview.Count != 2 || got.Preview.Bytes != 200 {
		t.Fatalf("saved: %d %s", r.status, r.body)
	}
	e.settle()
	if !e.fake.FS.Exists("/data/dl/a.mkv") {
		t.Fatal("saving settings moved something")
	}

	// A stale or missing confirmCount is refused, with the real count.
	for _, c := range []any{nil, 1, 3} {
		b := map[string]any{"enabled": true, "base": "/media"}
		if c != nil {
			b["confirmCount"] = c
		}
		r := e.putMover(b)
		var conflict struct {
			Error string
			Count int
			Bytes int64
		}
		r.json(t, &conflict)
		if r.status != 409 || conflict.Count != 2 || conflict.Bytes != 200 || conflict.Error == "" {
			t.Errorf("confirmCount %v: %d %s", c, r.status, r.body)
		}
	}
	if e.mover.Settings().Enabled || !e.fake.FS.Exists("/data/dl/a.mkv") {
		t.Fatal("a refused request changed something")
	}

	// The right count switches it on and sweeps.
	r = e.putMover(map[string]any{"enabled": true, "base": "/media", "confirmCount": 2})
	r.json(t, &got)
	if r.status != 200 || !got.Enabled {
		t.Fatalf("on: %d %s", r.status, r.body)
	}
	e.settle()
	if !e.fake.FS.Exists("/media/TV/a.mkv") || !e.fake.FS.Exists("/media/TV/b.mkv") {
		t.Errorf("sweep did not move them: %v", e.fake.FS.List("/media/TV"))
	}
	// Already on: saving needs no confirmation. Off again.
	if r := e.putMover(map[string]any{"enabled": true, "base": "/media"}); r.status != 200 {
		t.Errorf("save while on: %d %s", r.status, r.body)
	}
	r = e.putMover(map[string]any{"enabled": false, "base": "/media"})
	r.json(t, &got)
	if r.status != 200 || got.Enabled {
		t.Errorf("off: %d %s", r.status, r.body)
	}

	for name, b := range map[string]map[string]any{
		"relative base": {"enabled": false, "base": "media"},
		"bad override":  {"enabled": false, "base": "/media", "overrides": map[string]string{"a/b": "/x"}},
		"unknown field": {"enabled": false, "base": "/media", "extra": 1},
	} {
		if r := e.putMover(b); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
}

// sameDisk puts /data and /media on one filesystem: one device and one mount
// point, so a move between them is a single rename.
func (e *env) sameDisk() {
	e.fake.FS.Mount("/", 1)
	e.fake.FS.MkdirAll("/media")
	e.fake.FS.MkdirAll("/data")
}

// A folder save carries no "enabled": it must leave the switch as it is, in
// both states, and turning on from off still needs a matching count.
func TestFolderOnlyPutLeavesEnabledAlone(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.sameDisk()
	e.fake.FS.MkdirAll("/media/TV")
	e.fake.FS.WriteFile("/data/dl/a.mkv", 100)
	x := torrent("H1", "a.mkv")
	x.Custom["1"] = "TV"
	e.add(x)
	e.mover.Sweep()
	e.settle()

	var got struct{ Enabled bool }
	r := e.putMover(map[string]any{"base": "/media", "overrides": map[string]string{"Docs": "/media/docs"}})
	r.json(t, &got)
	if r.status != 200 || got.Enabled || e.mover.Settings().Enabled {
		t.Fatalf("folder save while off: %d %s", r.status, r.body)
	}
	// Off to on still needs the count.
	if r := e.putMover(map[string]any{"enabled": true, "base": "/media"}); r.status != 409 {
		t.Fatalf("on without a count: %d %s", r.status, r.body)
	}
	if r := e.putMover(map[string]any{"enabled": true, "base": "/media", "confirmCount": 1}); r.status != 200 {
		t.Fatalf("on: %d %s", r.status, r.body)
	}
	e.settle()
	r = e.putMover(map[string]any{"base": "/media", "overrides": map[string]string{"Docs": "/media/d2"}})
	r.json(t, &got)
	if r.status != 200 || !got.Enabled || !e.mover.Settings().Enabled {
		t.Fatalf("folder save while on turned it off: %d %s", r.status, r.body)
	}
}
