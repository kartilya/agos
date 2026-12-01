package qbit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit/fake"
)

const hUp = "ABCDEF0123456789ABCDEF0123456789ABCDEF01"

func rigAt(t testing.TB, version string) (*Client, *fake.Server) {
	t.Helper()
	srv := fake.New(version)
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL()})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv.Add(fake.Torrent{Hash: hUp, Name: "Show.S01", State: "downloading"})
	return c, srv
}

// callsTo is every request the server saw for this API path.
func callsTo(srv *fake.Server, api string) []fake.Call {
	var out []fake.Call
	for _, c := range srv.Calls() {
		if strings.HasSuffix(c.Path, "/api/v2/"+api) {
			out = append(out, c)
		}
	}
	return out
}

func one(t *testing.T, srv *fake.Server, api string) fake.Call {
	t.Helper()
	got := callsTo(srv, api)
	if len(got) != 1 {
		t.Fatalf("%s: %d calls, want 1", api, len(got))
	}
	return got[0]
}

func TestStopUsesPauseBefore211AndStopFrom211(t *testing.T) {
	for _, tc := range []struct{ version, stop, start string }{
		{"2.8.3", "torrents/pause", "torrents/resume"},
		{"2.10.4", "torrents/pause", "torrents/resume"},
		{"2.11.2", "torrents/stop", "torrents/start"},
	} {
		c, srv := rigAt(t, tc.version)
		if err := c.Stop(context.Background(), hUp); err != nil {
			t.Fatal(err)
		}
		if got := one(t, srv, tc.stop).Form.Get("hashes"); got != strings.ToLower(hUp) {
			t.Errorf("%s: stop sent %s hashes=%q", tc.version, tc.stop, got)
		}
		if err := c.Start(context.Background(), hUp); err != nil {
			t.Fatal(err)
		}
		if got := one(t, srv, tc.start).Form.Get("hashes"); got != strings.ToLower(hUp) {
			t.Errorf("%s: start sent %s hashes=%q", tc.version, tc.start, got)
		}
	}
}

func TestRecheckAndAnnounceSendTheHash(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.Recheck(context.Background(), hUp); err != nil {
		t.Fatal(err)
	}
	if err := c.Announce(context.Background(), hUp); err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"torrents/recheck", "torrents/reannounce"} {
		if got := one(t, srv, api).Form.Get("hashes"); got != strings.ToLower(hUp) {
			t.Errorf("%s hashes=%q", api, got)
		}
	}
}

func TestSetLabelCreatesTheCategoryFirst(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.SetLabel(context.Background(), hUp, "TV"); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, call := range srv.Calls() {
		if i := strings.Index(call.Path, "/api/v2/torrents/"); i >= 0 {
			order = append(order, call.Path[i+len("/api/v2/torrents/"):])
		}
	}
	want := []string{"createCategory", "setCategory"}
	if len(order) != 2 || order[0] != want[0] || order[1] != want[1] {
		t.Fatalf("calls %v, want %v", order, want)
	}
	cc := one(t, srv, "torrents/createCategory").Form
	if cc.Get("category") != "TV" || !cc.Has("savePath") || cc.Get("savePath") != "" {
		t.Errorf("createCategory form %v", cc)
	}
	sc := one(t, srv, "torrents/setCategory").Form
	if sc.Get("hashes") != strings.ToLower(hUp) || sc.Get("category") != "TV" {
		t.Errorf("setCategory form %v", sc)
	}
	if tr, _ := srv.Torrent(hUp); tr.Category != "TV" {
		t.Errorf("category %q", tr.Category)
	}
}

func TestCategoryAlreadyExistsCountsAsSuccess(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.SetLabel(context.Background(), hUp, "TV"); err != nil {
		t.Fatal(err)
	}
	// The fake answers 409 for the second create.
	if err := c.SetLabel(context.Background(), hUp, "TV"); err != nil {
		t.Fatalf("second SetLabel: %v", err)
	}
	if n := len(callsTo(srv, "torrents/createCategory")); n != 2 {
		t.Errorf("%d creates, want 2", n)
	}
}

func TestClearingALabelSetsTheEmptyCategory(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.SetLabel(context.Background(), hUp, ""); err != nil {
		t.Fatal(err)
	}
	if n := len(callsTo(srv, "torrents/createCategory")); n != 0 {
		t.Errorf("%d creates for an empty label", n)
	}
	f := one(t, srv, "torrents/setCategory").Form
	if !f.Has("category") || f.Get("category") != "" {
		t.Errorf("setCategory form %v", f)
	}
}

func TestSetLabelRefusedNameIsUserText(t *testing.T) {
	c, _ := rigAt(t, "2.11.2")
	err := c.SetLabel(context.Background(), hUp, `a\b`)
	var ut client.UserText
	if !errors.Is(err, client.ErrBadLabel) || !errors.As(err, &ut) {
		t.Fatalf("got %v", err)
	}
}

func TestRemoveWithDataSendsDeleteFilesTrue(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.Remove(context.Background(), hUp, true); err != nil {
		t.Fatal(err)
	}
	f := one(t, srv, "torrents/delete").Form
	if f.Get("hashes") != strings.ToLower(hUp) || f.Get("deleteFiles") != "true" {
		t.Errorf("form %v", f)
	}
	if _, ok := srv.Torrent(hUp); ok {
		t.Error("torrent still there")
	}
}

func TestRemoveWithoutDataSendsDeleteFilesFalse(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.Remove(context.Background(), hUp, false); err != nil {
		t.Fatal(err)
	}
	if got := one(t, srv, "torrents/delete").Form.Get("deleteFiles"); got != "false" {
		t.Errorf("deleteFiles=%q", got)
	}
}

func TestRemoveUnknownHashIsNotFound(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	err := c.Remove(context.Background(), "0000000000000000000000000000000000000000", true)
	if !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if n := len(callsTo(srv, "torrents/delete")); n != 0 {
		t.Errorf("%d delete calls for a missing torrent", n)
	}
}

func TestSpeedLimitsConvertBytesAndKB(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetLimits(1048576, 0)
	down, up, err := c.SpeedLimits(context.Background())
	if err != nil || down != 1024 || up != 0 {
		t.Fatalf("down %d up %d err %v", down, up, err)
	}
	if err := c.SetSpeedLimits(context.Background(), 500, 0); err != nil {
		t.Fatal(err)
	}
	if got := one(t, srv, "transfer/setDownloadLimit").Form.Get("limit"); got != "512000" {
		t.Errorf("down limit sent %q", got)
	}
	if got := one(t, srv, "transfer/setUploadLimit").Form.Get("limit"); got != "0" {
		t.Errorf("up limit sent %q", got)
	}
	if d, u := srv.Limits(); d != 512000 || u != 0 {
		t.Errorf("server holds %d %d", d, u)
	}
}

func TestSpeedLimitUnderOneKBIsNotUnlimited(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetLimits(100, -1)
	down, up, err := c.SpeedLimits(context.Background())
	if err != nil || down != 1 || up != 0 {
		t.Fatalf("down %d up %d err %v", down, up, err)
	}
}

func TestHashesSentAreLowerCase(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.SetFiles(hUp, []fake.File{{Index: 0, Name: "a", Size: 1}, {Index: 1, Name: "b", Size: 1}})
	srv.SetExport(hUp, []byte("d4:infoe"))
	ctx := context.Background()
	steps := []func() error{
		func() error { return c.Start(ctx, hUp) },
		func() error { return c.Stop(ctx, hUp) },
		func() error { return c.Recheck(ctx, hUp) },
		func() error { return c.Announce(ctx, hUp) },
		func() error { return c.SetLabel(ctx, hUp, "TV") },
		func() error { _, err := c.Present(ctx, hUp); return err },
		func() error { _, err := c.Files(ctx, hUp); return err },
		func() error { _, err := c.Peers(ctx, hUp); return err },
		func() error { _, err := c.Trackers(ctx, hUp); return err },
		func() error { _, err := c.Info(ctx, hUp); return err },
		func() error { return c.SetFilePriorities(ctx, hUp, []int{0}, 2) },
		func() error { return c.SetAllFilePriorities(ctx, hUp, 0) },
		func() error { return c.AddTracker(ctx, hUp, "https://t.example/announce") },
		func() error { _, err := c.TorrentFile(ctx, hUp); return err },
		func() error { _, err := c.ConfirmAdded(ctx, hUp, "TV"); return err },
		func() error { _, err := c.TrackerHosts(ctx, []string{hUp}); return err },
		func() error { return c.Remove(ctx, hUp, false) },
	}
	for i, step := range steps {
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	checked := 0
	for _, call := range srv.Calls() {
		for _, key := range []string{"hash", "hashes"} {
			if v := call.Form.Get(key); v != "" {
				checked++
				if v != strings.ToLower(v) {
					t.Errorf("%s sent %s=%q", call.Path, key, v)
				}
			}
		}
	}
	if checked < len(steps) {
		t.Errorf("only %d hash values seen", checked)
	}
}

func TestTheClientImplementsTheInterfaces(t *testing.T) {
	var c any = &Client{}
	if _, ok := c.(client.Client); !ok {
		t.Error("not a client.Client")
	}
	if _, ok := c.(client.SignInRetrier); !ok {
		t.Error("not a SignInRetrier")
	}
	for name, ok := range map[string]bool{
		"FS":             isA[client.FS](c),
		"RemovePlanner":  isA[client.RemovePlanner](c),
		"OwnMarker":      isA[client.OwnMarker](c),
		"CheckRestarter": isA[client.CheckRestarter](c),
		"Restartable":    isA[client.Restartable](c),
		"DiskProber":     isA[client.DiskProber](c),
		"TrackerToggler": isA[client.TrackerToggler](c),
	} {
		if ok {
			t.Errorf("qBittorrent implements %s", name)
		}
	}
}

func isA[T any](v any) bool { _, ok := v.(T); return ok }

func TestAutoManagementDefault(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if _, err := c.AutoManagementDefault(context.Background()); err == nil {
		t.Error("expected an error from a server with no app/preferences")
	}
	for _, want := range []bool{true, false} {
		srv.SetPreferences(map[string]any{"auto_tmm_enabled": want})
		got, err := c.AutoManagementDefault(context.Background())
		if err != nil || got != want {
			t.Errorf("want %v: got %v err %v", want, got, err)
		}
	}
}
