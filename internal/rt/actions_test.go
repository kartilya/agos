package rt

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/xmlrpc"
)

var bg = context.Background()

func call(method string, args ...any) fake.Call { return fake.Call{Method: method, Args: args} }

func wantCalls(t *testing.T, srv *fake.Server, want ...fake.Call) {
	t.Helper()
	if got := srv.CallLog(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls:\n got  %#v\n want %#v", got, want)
	}
}

func TestActionsSendTheExpectedCalls(t *testing.T) {
	tests := []struct {
		name string
		run  func(c *Client) error
		want []fake.Call
	}{
		{"Start", func(c *Client) error { return c.Start(bg, "H1") },
			[]fake.Call{call("d.start", []any{"H1"}...)}},
		{"Stop", func(c *Client) error { return c.Stop(bg, "H1") },
			[]fake.Call{call("t.multicall", []any{"H1", "", "t.is_busy=", "t.latest_event="}...), call("d.stop", []any{"H1"}...), call("d.close", []any{"H1"}...)}},
		{"Recheck", func(c *Client) error { return c.Recheck(bg, "H1") },
			[]fake.Call{call("d.check_hash", []any{"H1"}...)}},
		{"SetLabel", func(c *Client) error { return c.SetLabel(bg, "H1", "TV") },
			[]fake.Call{call("d.custom1.set", []any{"H1", "TV"}...)}},
		{"Erase", func(c *Client) error { return c.Erase(bg, "H1") },
			[]fake.Call{call("d.erase", []any{"H1"}...)}},
		{"SetDirectory", func(c *Client) error { return c.SetDirectory(bg, "H1", "/data/Media/TV") },
			[]fake.Call{call("d.directory.set", []any{"H1", "/data/Media/TV"}...), call("d.save_full_session", []any{"H1"}...)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, srv := newClient(t)
			srv.Add(fake.T{Hash: "H1"})
			if err := tc.run(c); err != nil {
				t.Fatal(err)
			}
			wantCalls(t, srv, tc.want...)
		})
	}
}

func TestActionsChangeTheTorrent(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", Active: false})
	if err := c.Start(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	if tr, _ := srv.Torrent("H1"); !tr.Active {
		t.Error("Start did not start it")
	}
	if err := c.SetLabel(bg, "H1", "a,b \"c\" \\ ; d"); err != nil {
		t.Fatalf("SetLabel passes the label as a parameter, so any text is fine: %v", err)
	}
	if tr, _ := srv.Torrent("H1"); tr.Custom["1"] != "a,b \"c\" \\ ; d" {
		t.Errorf("label = %q", tr.Custom["1"])
	}
	if err := c.Erase(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := srv.Torrent("H1"); ok {
		t.Error("still there after Erase")
	}
}

func TestStopDoesNotCloseWhenStopFails(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1"})
	srv.Fail("d.stop", "boom")
	if err := c.Stop(bg, "H1"); err == nil {
		t.Fatal("want an error")
	}
	if got := srv.Calls(); !reflect.DeepEqual(got, []string{"t.multicall", "d.stop"}) {
		t.Errorf("calls = %v, want the tracker check and d.stop only", got)
	}
}

func TestSetDirectorySaveFailureIsDistinguishable(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", Directory: "/old"})
	srv.Fail("d.save_full_session", "disk full")
	err := c.SetDirectory(bg, "H1", "/new")
	if !errors.Is(err, ErrSessionSave) {
		t.Fatalf("err = %v, want ErrSessionSave", err)
	}
	if tr, _ := srv.Torrent("H1"); tr.Directory != "/new" {
		t.Error("the directory change should have happened")
	}

	// A failed d.directory.set is a plain error and saves nothing.
	c2, srv2 := newClient(t)
	srv2.Fail("d.directory.set", "nope")
	err = c2.SetDirectory(bg, "X", "/new")
	if err == nil || errors.Is(err, ErrSessionSave) {
		t.Fatalf("err = %v", err)
	}
	if got := srv2.Calls(); !reflect.DeepEqual(got, []string{"d.directory.set"}) {
		t.Errorf("calls = %v", got)
	}
}

func fixedClock(c *Client) {
	c.now = func() time.Time { return time.Unix(1700000000, 0) }
}

func TestLoadRawCarriesBothExtrasAndTheBytes(t *testing.T) {
	data := []byte("d4:infod4:name1:xee\x00\xff")
	for _, start := range []bool{true, false} {
		c, srv := newClient(t)
		fixedClock(c)
		if err := c.LoadRaw(bg, data, start, "TV Shows"); err != nil {
			t.Fatal(err)
		}
		method := "load.raw"
		if start {
			method = "load.raw_start"
		}
		wantCalls(t, srv, fake.Call{Method: method, Args: []any{
			"", data, `d.custom1.set="TV Shows"`, "d.custom.set=agos,1", "d.custom.set=addtime,1700000000",
		}})
	}
}

func TestLoadMagnet(t *testing.T) {
	uri := "magnet:?xt=urn:btih:ABC&dn=A+B&tr=http%3A%2F%2Fx%2Fa%3Fb%3Dc"
	for _, start := range []bool{true, false} {
		c, srv := newClient(t)
		fixedClock(c)
		if err := c.LoadMagnet(bg, uri, start, "Movies"); err != nil {
			t.Fatal(err)
		}
		method := "load.normal"
		if start {
			method = "load.start"
		}
		wantCalls(t, srv, fake.Call{Method: method, Args: []any{
			"", uri, `d.custom1.set="Movies"`, "d.custom.set=agos,1", "d.custom.set=addtime,1700000000",
		}})
	}
}

func TestLoadWithNoLabelLeavesLabelAlone(t *testing.T) {
	c, srv := newClient(t)
	fixedClock(c)
	if err := c.LoadMagnet(bg, "magnet:?xt=urn:btih:ABC", true, ""); err != nil {
		t.Fatal(err)
	}
	l := srv.Loads()
	if len(l) != 1 || !reflect.DeepEqual(l[0].Extras, []string{"d.custom.set=agos,1", "d.custom.set=addtime,1700000000"}) {
		t.Errorf("loads = %+v", l)
	}
}

// The extras are command strings rtorrent parses, so a label that could end
// the string or start another command is refused before anything is sent.
func TestLoadRefusesLabelsRtorrentWouldMisparse(t *testing.T) {
	bad := []string{"a,b", `a"b`, `a\b`, "a\nb", "a\rb", "a;b", "a\x00b", "a\tb", "$(x)", "a{b", "a}b", "x;load.start=/etc"}
	for _, label := range bad {
		c, srv := newClient(t)
		if err := c.LoadRaw(bg, []byte("x"), true, label); !errors.Is(err, ErrBadLabel) {
			t.Errorf("LoadRaw(%q) err = %v, want ErrBadLabel", label, err)
		}
		if err := c.LoadMagnet(bg, "magnet:?xt=urn:btih:A", true, label); !errors.Is(err, ErrBadLabel) {
			t.Errorf("LoadMagnet(%q) err = %v, want ErrBadLabel", label, err)
		}
		if n := len(srv.CallLog()); n != 0 {
			t.Errorf("%q: %d calls were made", label, n)
		}
	}
	// The message says what to do.
	c, _ := newClient(t)
	err := c.LoadRaw(bg, []byte("x"), true, "a,b")
	if err == nil || !strings.Contains(err.Error(), "SetLabel") {
		t.Errorf("error should point at SetLabel: %v", err)
	}
	// Ordinary labels pass.
	for _, ok := range []string{"TV", "Movies (4K)", "Kids & Family", "Café", "a=b"} {
		c, _ := newClient(t)
		if err := c.LoadRaw(bg, []byte("x"), true, ok); err != nil {
			t.Errorf("label %q: %v", ok, err)
		}
	}
}

func TestLoadRefusesEmptyPayload(t *testing.T) {
	c, srv := newClient(t)
	if err := c.LoadRaw(bg, nil, true, "TV"); err == nil {
		t.Error("empty torrent accepted")
	}
	if err := c.LoadMagnet(bg, "", true, "TV"); err == nil {
		t.Error("empty uri accepted")
	}
	if len(srv.CallLog()) != 0 {
		t.Error("calls were made")
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	c, srv := newClient(t)
	srv.SetDefaultDir("/data/Media")
	if err := c.SetXMLRPCLimit(bg, 8<<20); err != nil {
		t.Fatal(err)
	}
	n, err := c.XMLRPCLimit(bg)
	if err != nil || n != 8<<20 {
		t.Fatalf("limit = %d, %v", n, err)
	}
	dir, err := c.DefaultDir(bg)
	if err != nil || dir != "/data/Media" {
		t.Fatalf("dir = %q, %v", dir, err)
	}
	wantCalls(t, srv,
		fake.Call{Method: "network.xmlrpc.size_limit.set", Args: []any{"", int64(8 << 20)}},
		fake.Call{Method: "network.xmlrpc.size_limit", Args: []any{}},
		fake.Call{Method: "directory.default", Args: []any{}},
	)
}

func TestParseIntRejectsTrailingJunk(t *testing.T) {
	for in, want := range map[string]int64{"1700000000": 1700000000, "": 0, "12abc": 0, "abc": 0, "1 2": 0, "-5": -5} {
		if got := parseInt(in); got != want {
			t.Errorf("parseInt(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestCheckStateReadsAQueuedCheckAndRestartCheckPutsItBack(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", Hashing: true, Wanted: true, Active: true})
	got, err := c.CheckState(bg, "H1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (client.CheckState{Queued: true, Started: true}); got != want {
		t.Errorf("state = %+v, want %+v", got, want)
	}
	old := restartPause
	restartPause = time.Millisecond
	t.Cleanup(func() { restartPause = old })
	before := len(srv.Calls())
	if err := c.RestartCheck(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	// It was started, so it is started again and rtorrent checks it first.
	if got := srv.Calls()[before:]; !reflect.DeepEqual(got, []string{"d.state", "t.multicall", "d.stop", "d.close", "d.start"}) {
		t.Errorf("calls = %v, want state, the tracker check, stop, close, start", got)
	}
}

func TestRestartCheckOnAStoppedTorrentChecksItAndLeavesItStopped(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", Hashing: true})
	old := restartPause
	restartPause = time.Millisecond
	t.Cleanup(func() { restartPause = old })
	before := len(srv.Calls())
	if err := c.RestartCheck(bg, "H1"); err != nil {
		t.Fatal(err)
	}
	if got := srv.Calls()[before:]; !reflect.DeepEqual(got, []string{"d.state", "t.multicall", "d.stop", "d.close", "d.check_hash"}) {
		t.Errorf("calls = %v, want state, the tracker check, stop, close, check", got)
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
		if got := IsNoSuchTorrent(&xmlrpc.Fault{Code: -501, Message: msg}); got != want {
			t.Errorf("fault %q: %v, want %v", msg, got, want)
		}
	}
	if IsNoSuchTorrent(errors.New("Could not find info-hash.")) {
		t.Error("only an XML-RPC fault counts")
	}
	if IsNoSuchTorrent(nil) {
		t.Error("nil")
	}
}

func TestRestartCheckPutsTheTorrentBackWhenItIsCancelledMidPause(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "H1", Hashing: true, Wanted: true, Active: true})
	old := restartPause
	restartPause = time.Minute
	t.Cleanup(func() { restartPause = old })
	ctx, cancel := context.WithCancel(bg)
	time.AfterFunc(50*time.Millisecond, cancel)
	before := len(srv.Calls())
	if err := c.RestartCheck(ctx, "H1"); err != nil {
		t.Fatal(err)
	}
	if got := srv.Calls()[before:]; !reflect.DeepEqual(got, []string{"d.state", "t.multicall", "d.stop", "d.close", "d.start"}) {
		t.Errorf("calls = %v, want it started again though the wait was cut short", got)
	}
}
