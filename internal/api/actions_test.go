package api

import (
	"context"
	"errors"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/scgi"
	"path"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/xmlrpc"
)

func (e *env) noQueueTraffic() func() {
	e.t.Helper()
	ups, cancel := e.queue.Subscribe()
	return func() {
		e.t.Helper()
		defer cancel()
		select {
		case u := <-ups:
			e.t.Errorf("something was enqueued: %+v", u)
		default:
		}
	}
}

func (e *env) activity(kind string) []db.Activity {
	e.t.Helper()
	list, err := e.db.ListActivity(0, 50, []string{kind})
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

func TestStartStopRecheckAndLabel(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	x := torrent("H1", "Show.S01")
	x.Active = false
	e.add(x)

	r, ups := e.postAction(map[string]any{"kind": "start", "hashes": []string{"H1"}})
	if r.status != 202 || ups[0].State != queue.StateDone || ups[0].Label != "Start Show.S01" {
		t.Fatalf("start: %d %s %+v", r.status, r.body, ups)
	}
	if got, _ := e.fake.Torrent("H1"); !got.Active {
		t.Error("torrent was not started")
	}
	_, ups = e.postAction(map[string]any{"kind": "stop", "hashes": []string{"H1"}})
	if got, _ := e.fake.Torrent("H1"); got.Active || ups[0].Label != "Stop Show.S01" {
		t.Errorf("stop: %+v %+v", got, ups)
	}
	_, ups = e.postAction(map[string]any{"kind": "recheck", "hashes": []string{"H1"}})
	if got, _ := e.fake.Torrent("H1"); !got.Hashing || ups[0].Label != "Recheck Show.S01" {
		t.Errorf("recheck: %+v %+v", got, ups)
	}
	_, ups = e.postAction(map[string]any{"kind": "label", "hashes": []string{"H1"}, "label": "tv"})
	if got, _ := e.fake.Torrent("H1"); got.Custom["1"] != "tv" || ups[0].State != queue.StateDone || ups[0].Label != "Label Show.S01" {
		t.Errorf("label: %+v %+v", got, ups)
	}
	if a := e.activity("labelled"); len(a) != 1 || a[0].Detail != "tv" || a[0].Hash != "H1" || a[0].Name != "Show.S01" {
		t.Errorf("labelled activity = %+v", a)
	}
	// An empty string clears the label.
	e.postAction(map[string]any{"kind": "label", "hashes": []string{"H1"}, "label": ""})
	if got, _ := e.fake.Torrent("H1"); got.Custom["1"] != "" {
		t.Errorf("label not cleared: %+v", got.Custom)
	}
	if a := e.activity("labelled"); len(a) != 2 || a[0].Detail != "" {
		t.Errorf("labelled activity after clear = %+v", a)
	}
}

func TestOneActionPerHashInOrder(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "A"), torrent("H2", "B"), torrent("H3", "C"))
	r, ups := e.postAction(map[string]any{"kind": "recheck", "hashes": []string{"H3", "H1", "H2"}})
	if r.status != 202 || len(ups) != 3 || ups[0].Hash != "H3" || ups[1].Hash != "H1" || ups[2].Hash != "H2" {
		t.Errorf("%d %s %+v", r.status, r.body, ups)
	}
}

func TestActionsAreValidatedBeforeAnythingIsEnqueued(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	many := make([]string, 5001)
	for i := range many {
		many[i] = "H1"
	}
	cases := []struct {
		name string
		body any
		want string
	}{
		{"unknown kind", map[string]any{"kind": "explode", "hashes": []string{"H1"}}, "explode"},
		{"missing kind", map[string]any{"hashes": []string{"H1"}}, "kind"},
		{"no hashes", map[string]any{"kind": "stop", "hashes": []string{}}, "at least one"},
		{"null hashes", map[string]any{"kind": "stop"}, "at least one"},
		{"too many", map[string]any{"kind": "stop", "hashes": many}, "5000"},
		{"second hash unknown", map[string]any{"kind": "stop", "hashes": []string{"H1", "GHOST"}}, "GHOST"},
		{"label without label", map[string]any{"kind": "label", "hashes": []string{"H1"}}, "label"},
		{"unknown field", `{"kind":"stop","hashes":["H1"],"bogus":1}`, "read"},
	}
	for _, c := range cases {
		check := e.noQueueTraffic()
		r := e.do("POST", "/api/actions", c.body)
		if r.status != 400 || !strings.Contains(r.errText(t), c.want) {
			t.Errorf("%s: %d %s, want 400 mentioning %q", c.name, r.status, r.body, c.want)
		}
		check()
	}
	if got, _ := e.fake.Torrent("H1"); !got.Active {
		t.Error("a refused request still stopped the torrent")
	}
}

func TestRemoveKeepsDataByDefault(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	e.fake.FS.MkdirAll("/data/dl")
	e.fake.FS.WriteFile("/data/dl/Show.S01", 100)
	r, ups := e.postAction(map[string]any{"kind": "remove", "hashes": []string{"H1"}})
	if r.status != 202 || ups[0].State != queue.StateDone || ups[0].Label != "Remove Show.S01" {
		t.Fatalf("%d %s %+v", r.status, r.body, ups)
	}
	if _, ok := e.fake.Torrent("H1"); ok {
		t.Error("torrent was not erased")
	}
	if !e.fake.FS.Exists("/data/dl/Show.S01") {
		t.Error("files were deleted without withData")
	}
	if a := e.activity("removed"); len(a) != 1 || a[0].Detail != "files kept" || a[0].Name != "Show.S01" {
		t.Errorf("removed activity = %+v", a)
	}
}

func TestRemoveWithDataStopsErasesThenDeletes(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	x := torrent("H1", "Show.S01")
	x.Multi, x.Directory, x.BasePath = true, "/data/dl/Show.S01", "/data/dl/Show.S01"
	e.add(x)
	e.fake.FS.MkdirAll("/data/dl/Show.S01")
	e.fake.FS.WriteFile("/data/dl/Show.S01/e01.mkv", 100)
	e.fake.FS.WriteFile("/data/dl/Keep.mkv", 5)
	r, ups := e.postAction(map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
	if r.status != 202 || ups[0].State != queue.StateDone || ups[0].Label != "Remove Show.S01 and its files" {
		t.Fatalf("%d %s %+v", r.status, r.body, ups)
	}
	if e.fake.FS.Exists("/data/dl/Show.S01") || !e.fake.FS.Exists("/data/dl/Keep.mkv") {
		t.Error("wrong files deleted")
	}
	var order []string
	for _, m := range e.fake.Calls() {
		switch m {
		case "d.stop", "d.close", "d.erase", "execute.throw":
			order = append(order, m)
		}
	}
	if strings.Join(order, " ") != "d.stop d.close d.erase execute.throw" {
		t.Errorf("order = %v", order)
	}
	if a := e.activity("removed"); len(a) != 1 || a[0].Detail != "files deleted" {
		t.Errorf("removed activity = %+v", a)
	}
}

func TestRemoveWithDataIsRefusedForUnsafePaths(t *testing.T) {
	cases := []struct {
		name, dir, base string
		multi           bool
	}{
		{"the download folder itself", "/data/dl", "/data/dl", false},
		{"the download folder, multi-file", "/data/dl", "/data/dl", true},
		{"no directory and no base path", "", "", false},
		{"a relative path", "/data/dl", "dl/Show", false},
		{"outside the torrent's own folder", "/data/dl", "/etc/passwd", false},
		{"above the torrent's own folder", "/data/dl/sub", "/data/dl", false},
		{"the folder it sits in", "/data/dl/sub", "/data/dl/sub", false},
		{"a sibling prefix", "/data/dl", "/data/dl2/Show", false},
		{"a dot-dot escape", "/data/dl", "/data/dl/../other/Show", false},
		{"a protected path", "/data/keep", "/data/keep/Show", false},
		{"the root", "/", "/", false},
		{"one level below the root", "/", "/data", false},
	}
	for _, c := range cases {
		e := newEnv(t)
		e.signIn()
		e.client.Protect("/data/keep/Show")
		x := torrent("H1", "Show")
		x.Directory, x.BasePath, x.Multi = c.dir, c.base, c.multi
		e.add(x)
		e.fake.FS.MkdirAll("/data/dl/Show")
		check := e.noQueueTraffic()
		r := e.do("POST", "/api/actions", map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
		if r.status != 400 || r.errText(t) == "" {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
		check()
		if _, ok := e.fake.Torrent("H1"); !ok {
			t.Errorf("%s: the torrent was erased", c.name)
		}
		for _, m := range e.fake.Calls() {
			if m == "d.erase" || m == "d.stop" || strings.HasPrefix(m, "execute") {
				t.Errorf("%s: rtorrent was asked to %s", c.name, m)
			}
		}
	}
}

func TestRemoveWithDataRefusesTheWholeBatchIfOneIsUnsafe(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	bad := torrent("H2", "Bad")
	bad.BasePath = "/etc/elsewhere"
	e.add(torrent("H1", "Good"), bad)
	check := e.noQueueTraffic()
	r := e.do("POST", "/api/actions", map[string]any{"kind": "remove", "hashes": []string{"H1", "H2"}, "withData": true})
	if r.status != 400 || !strings.Contains(r.errText(t), "Bad") {
		t.Errorf("%d %s", r.status, r.body)
	}
	check()
	if _, ok := e.fake.Torrent("H1"); !ok {
		t.Error("the good torrent was removed from a refused batch")
	}
}

func TestRemoveTreeRefusalIsTheSecondLineOfDefence(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	// The request-time check passes: the path is inside the torrent's folder
	// and is not itself protected. But it holds a protected path, which only
	// RemoveTree notices.
	e.client.Protect("/data/dl/Show/precious")
	e.add(torrent("H1", "Show"))
	e.fake.FS.MkdirAll("/data/dl/Show/precious")
	r, ups := e.postAction(map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
	if r.status != 202 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if ups[0].State != queue.StateFailed || !strings.Contains(ups[0].Error, "removed") ||
		!strings.Contains(ups[0].Error, "left at /data/dl/Show") {
		t.Errorf("update = %+v", ups[0])
	}
	if !e.fake.FS.Exists("/data/dl/Show/precious") {
		t.Error("protected files were deleted")
	}
	if _, ok := e.fake.Torrent("H1"); ok {
		t.Error("the torrent should have been erased before the files step failed")
	}
	if a := e.activity("removed"); len(a) != 0 {
		t.Errorf("removed activity written for a failed action: %+v", a)
	}
}

func TestFailedActionWritesNoActivity(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("H1", "Show.S01"))
	e.fake.Fail("d.custom1.set", "boom")
	_, ups := e.postAction(map[string]any{"kind": "label", "hashes": []string{"H1"}, "label": "tv"})
	if ups[0].State != queue.StateFailed || ups[0].Error != "boom" {
		t.Errorf("update = %+v", ups[0])
	}
	if a := e.activity("labelled"); len(a) != 0 {
		t.Errorf("activity = %+v", a)
	}
}

func TestRemoveIsHarmlessToRunTwice(t *testing.T) {
	// The queue reruns an action that timed out, and rtorrent may have done
	// it already. Run the action's body twice, as a retry would.
	for _, withData := range []bool{false, true} {
		e := newEnv(t)
		e.add(torrent("H1", "Show.S01"))
		e.fake.FS.MkdirAll("/data/dl")
		e.fake.FS.WriteFile("/data/dl/Show.S01", 100)
		tor, _ := e.store.Get("H1")
		act, err := (&server{deps: Deps{DB: e.db, RT: e.client, Store: e.store, Clock: e.clock.Now}}).removeAction(tor, withData)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := act.Do(context.Background()); err != nil {
				t.Fatalf("withData=%v run %d: %v", withData, i+1, err)
			}
		}
		if withData && e.fake.FS.Exists("/data/dl/Show.S01") {
			t.Error("files remain")
		}
		if got := len(e.activity("removed")); got != 2 {
			// Each completed run reports; the queue only runs a second time
			// after a retry, when the first never reached the end.
			t.Errorf("removed activity rows = %d", got)
		}
	}
}

func TestRemoveRetryAfterEraseStillDeletesTheData(t *testing.T) {
	e := newEnv(t)
	e.add(torrent("H1", "Show.S01"))
	e.fake.FS.MkdirAll("/data/dl")
	e.fake.FS.WriteFile("/data/dl/Show.S01", 100)
	tor, _ := e.store.Get("H1")
	act, _ := (&server{deps: Deps{DB: e.db, RT: e.client, Store: e.store, Clock: e.clock.Now}}).removeAction(tor, true)
	// The first attempt got as far as the erase, whose reply was lost.
	e.fake.DropReply("d.erase", 1, true)
	if err := act.Do(context.Background()); !errors.Is(err, scgi.ErrTimeout) {
		t.Fatalf("first run: %v", err)
	}
	if _, ok := e.fake.Torrent("H1"); ok {
		t.Fatal("the erase did not happen")
	}
	// The retry finds the torrent gone, which this action did itself.
	if err := act.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.fake.FS.Exists("/data/dl/Show.S01") {
		t.Error("the retry did not delete the data")
	}
}

func TestRemoveStillReportsOtherFaults(t *testing.T) {
	e := newEnv(t)
	e.add(torrent("H1", "Show.S01"))
	e.fake.Fail("d.erase", "disk on fire")
	tor, _ := e.store.Get("H1")
	act, _ := (&server{deps: Deps{DB: e.db, RT: e.client, Store: e.store, Clock: e.clock.Now}}).removeAction(tor, false)
	if err := act.Do(context.Background()); err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Errorf("err = %v", err)
	}
}

func TestNoSuchTorrentFault(t *testing.T) {
	for msg, want := range map[string]bool{
		"Could not find info-hash.":               true,
		"could not find info-hash":                true,
		"invalid parameters: info-hash not found": true,
		"Method not defined":                      false,
		"":                                        false,
	} {
		if got := isNoSuchTorrent(&xmlrpc.Fault{Code: -501, Message: msg}); got != want {
			t.Errorf("fault %q: %v, want %v", msg, got, want)
		}
	}
	if isNoSuchTorrent(errors.New("Could not find info-hash.")) {
		t.Error("only an XML-RPC fault counts")
	}
	if isNoSuchTorrent(nil) {
		t.Error("nil")
	}
}

func TestRemoveWithDataIsRefusedUntilTheDefaultFolderIsProtected(t *testing.T) {
	e := newEnv(t, func(d *Deps) {
		// A client that has not been told the default folder yet.
		network, address := e0(d)
		d.RT = rt.New(&scgi.Transport{Network: network, Address: address, Timeout: time.Second})
	})
	e.signIn()
	x := torrent("H1", "Show")
	x.Multi, x.Directory, x.BasePath = true, "/data/dl", "/data/dl" // the default folder itself
	e.add(x)
	e.fake.FS.MkdirAll("/data/dl")
	check := e.noQueueTraffic()
	r := e.do("POST", "/api/actions", map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
	if r.status != 400 || !strings.Contains(r.errText(t), "hasn't finished starting") {
		t.Errorf("%d %s", r.status, r.body)
	}
	check()
	if !e.fake.FS.Exists("/data/dl") {
		t.Error("the default folder was deleted")
	}
	// Removing without data is not held up.
	if r := e.do("POST", "/api/actions", map[string]any{"kind": "stop", "hashes": []string{"H1"}}); r.status != 202 {
		t.Errorf("stop: %d", r.status)
	}
}

func TestRemoveWithDataIsRefusedWhenOtherTorrentsShareTheFolder(t *testing.T) {
	cases := []struct {
		name, other string
		blocked     bool
	}{
		{"equal", "/data/dl/Show", true},
		{"inside", "/data/dl/Show/extras", true},
		{"containing", "/data/dl", true}, // an unrelated torrent whose files are the parent
		{"sibling with a shared name prefix", "/data/dl/Show 2", false},
		{"sibling elsewhere", "/data/other/Show", false},
	}
	for _, c := range cases {
		e := newEnv(t)
		e.signIn()
		o := torrent("H2", "Other")
		o.BasePath, o.Directory = c.other, path.Dir(c.other)
		e.add(torrent("H1", "Show"), o)
		e.fake.FS.MkdirAll("/data/dl/Show")
		check := e.noQueueTraffic()
		r := e.do("POST", "/api/actions", map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
		if c.blocked {
			want := "Other torrents keep files in the same folder, so Agos won't delete it. Remove the torrent without its data."
			if r.status != 400 || r.errText(t) != want {
				t.Errorf("%s: %d %s", c.name, r.status, r.body)
			}
			check()
			if _, ok := e.fake.Torrent("H1"); !ok {
				t.Errorf("%s: the torrent was erased", c.name)
			}
		} else if r.status != 202 {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
	}
}

func TestSharedFolderIsCheckedAgainJustBeforeTheDelete(t *testing.T) {
	e := newEnv(t)
	e.add(torrent("H1", "Show"))
	e.fake.FS.MkdirAll("/data/dl/Show")
	srv := &server{deps: Deps{DB: e.db, RT: e.client, Store: e.store, Clock: e.clock.Now}}
	tor, _ := e.store.Get("H1")
	act, err := srv.removeAction(tor, true)
	if err != nil {
		t.Fatal(err)
	}
	// After the request was accepted, another torrent arrives in that folder.
	// The action checks again before it changes anything, so the torrent is
	// kept.
	o := torrent("H2", "Other")
	o.BasePath = "/data/dl/Show/inner"
	e.add(o)
	err = act.Do(context.Background())
	if err == nil || !strings.Contains(err.Error(), "wasn't removed") || !strings.Contains(err.Error(), "Other torrents keep files in the same folder") {
		t.Errorf("err = %v", err)
	}
	if !e.fake.FS.Exists("/data/dl/Show") {
		t.Error("the shared folder was deleted")
	}
	if _, ok := e.fake.Torrent("H1"); !ok {
		t.Error("the torrent was erased although nothing should have changed")
	}
}

// The last check runs just before the delete, for a retry that finds the
// torrent already erased by its own earlier run.
func TestSharedFolderIsCheckedAgainOnARetryAfterTheErase(t *testing.T) {
	e := newEnv(t)
	e.add(torrent("H1", "Show"))
	e.fake.FS.MkdirAll("/data/dl/Show")
	srv := &server{deps: Deps{DB: e.db, RT: e.client, Store: e.store, Clock: e.clock.Now}}
	tor, _ := e.store.Get("H1")
	act, err := srv.removeAction(tor, true)
	if err != nil {
		t.Fatal(err)
	}
	e.fake.DropReply("d.erase", 1, true)
	if err := act.Do(context.Background()); !errors.Is(err, scgi.ErrTimeout) {
		t.Fatalf("first run: %v", err)
	}
	o := torrent("H2", "Other")
	o.BasePath = "/data/dl/Show/inner"
	e.add(o)
	err = act.Do(context.Background())
	if err == nil || !strings.Contains(err.Error(), "The torrent was removed") || !strings.Contains(err.Error(), "Other torrents keep files in the same folder") {
		t.Errorf("err = %v", err)
	}
	if !e.fake.FS.Exists("/data/dl/Show") {
		t.Error("the shared folder was deleted")
	}
}

func TestATimedOutDeleteStaysATimeoutButSaysWhereTheFilesAre(t *testing.T) {
	err := error(&rt.FilesLeftError{Path: "/data/dl/Show", Err: scgi.ErrTimeout})
	if !errors.Is(err, scgi.ErrTimeout) {
		t.Error("it must stay a timeout so the queue retries")
	}
	var g interface{ GiveUpMessage() string }
	if !errors.As(err, &g) || !strings.Contains(g.GiveUpMessage(), "removed") || !strings.Contains(g.GiveUpMessage(), "/data/dl/Show") {
		t.Errorf("give-up text = %v", err)
	}
	if !strings.Contains(err.Error(), "left at /data/dl/Show") {
		t.Errorf("error text = %v", err)
	}
}

// rtorrent reports no base path for a closed download. Where its files are is
// then worked out from the directory and the name.
func TestRemoveWithDataWorksFromTheDirectoryWhenTheBasePathIsEmpty(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	x := torrent("H1", "Show")
	x.Active, x.Open = false, false // stopped and closed: d.base_path is empty
	e.add(x)
	e.fake.FS.MkdirAll("/data/dl/Show")
	r, ups := e.postAction(map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
	if r.status != 202 || ups[0].State != queue.StateDone {
		t.Fatalf("%d %s %+v", r.status, r.body, ups)
	}
	if e.fake.FS.Exists("/data/dl/Show") {
		t.Error("the files were not deleted")
	}
}

func TestRemoveWithDataSeesAClosedTorrentThatSharesTheFolder(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	o := torrent("H2", "inner")
	o.Directory, o.BasePath, o.Active = "/data/dl/Show", "/data/dl/Show/inner", false // closed: no base path reported
	e.add(torrent("H1", "Show"), o)
	e.fake.FS.MkdirAll("/data/dl/Show")
	check := e.noQueueTraffic()
	r := e.do("POST", "/api/actions", map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
	if r.status != 400 {
		t.Errorf("%d %s", r.status, r.body)
	}
	check()
	if !e.fake.FS.Exists("/data/dl/Show") {
		t.Error("the shared folder was deleted")
	}
}

// A torrent whose place can't be worked out makes the check refuse.
func TestRemoveWithDataRefusesWhenAnotherTorrentsPlaceIsUnknown(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	o := torrent("H2", "Mystery")
	o.Directory, o.BasePath, o.Active = "", "", false
	e.add(torrent("H1", "Show"), o)
	e.fake.FS.MkdirAll("/data/dl/Show")
	check := e.noQueueTraffic()
	r := e.do("POST", "/api/actions", map[string]any{"kind": "remove", "hashes": []string{"H1"}, "withData": true})
	if r.status != 400 {
		t.Errorf("%d %s", r.status, r.body)
	}
	check()
	if !e.fake.FS.Exists("/data/dl/Show") {
		t.Error("files were deleted although another torrent's place is unknown")
	}
}
