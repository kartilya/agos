package qbit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit/fake"
)

var torrentBytes = []byte("d8:announce20:https://t.example/x4:infod4:name1:x6:lengthi1eee")

func TestAddCreatesTheCategoryFirst(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.AddFile(context.Background(), torrentBytes, "", client.AddOptions{Start: true, Label: "TV"}); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, call := range srv.Calls() {
		for _, api := range []string{"createCategory", "add"} {
			if strings.HasSuffix(call.Path, "/api/v2/torrents/"+api) {
				order = append(order, api)
			}
		}
	}
	if len(order) != 2 || order[0] != "createCategory" || order[1] != "add" {
		t.Fatalf("order %v", order)
	}
	add := one(t, srv, "torrents/add")
	if add.Form.Get("category") != "TV" {
		t.Errorf("add form %v", add.Form)
	}
	if string(add.Files["torrents"]) != string(torrentBytes) {
		t.Errorf("uploaded %q", add.Files["torrents"])
	}
}

func TestAddWithNoLabelCreatesNoCategory(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	if err := c.AddFile(context.Background(), torrentBytes, "", client.AddOptions{Start: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(callsTo(srv, "torrents/createCategory")); n != 0 {
		t.Errorf("%d creates", n)
	}
	if add := one(t, srv, "torrents/add"); add.Form.Has("category") {
		t.Errorf("add form %v", add.Form)
	}
}

func TestAddStoppedUsesTheRightFieldPerVersion(t *testing.T) {
	for _, tc := range []struct{ version, field, other string }{
		{"2.8.3", "paused", "stopped"},
		{"2.10.4", "paused", "stopped"},
		{"2.11.2", "stopped", "paused"},
	} {
		c, srv := rigAt(t, tc.version)
		if err := c.AddFile(context.Background(), torrentBytes, "", client.AddOptions{Start: false}); err != nil {
			t.Fatal(err)
		}
		f := one(t, srv, "torrents/add").Form
		if f.Get(tc.field) != "true" || f.Has(tc.other) {
			t.Errorf("%s: form %v", tc.version, f)
		}
		// Start true says so explicitly: the client's own "add paused" setting
		// must not win.
		c2, srv2 := rigAt(t, tc.version)
		if err := c2.AddMagnet(context.Background(), "magnet:?xt=urn:btih:"+hUp, hUp, client.AddOptions{Start: true}); err != nil {
			t.Fatal(err)
		}
		f2 := one(t, srv2, "torrents/add").Form
		if f2.Get(tc.field) != "false" || f2.Has(tc.other) {
			t.Errorf("%s start: form %v", tc.version, f2)
		}
	}
}

func TestAddMagnetGoesInUrls(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	magnet := "magnet:?xt=urn:btih:1111111111111111111111111111111111111111&dn=x"
	if err := c.AddMagnet(context.Background(), magnet, "", client.AddOptions{Start: true, Label: "Movies"}); err != nil {
		t.Fatal(err)
	}
	add := one(t, srv, "torrents/add")
	if add.Form.Get("urls") != magnet || add.Form.Get("category") != "Movies" || len(add.Files["torrents"]) != 0 {
		t.Errorf("form %v files %v", add.Form, add.Files)
	}
	if _, ok := srv.Torrent("1111111111111111111111111111111111111111"); !ok {
		t.Error("torrent not added")
	}
}

func TestAddRefusedByQBittorrentIsUserText(t *testing.T) {
	c, _ := rigAt(t, "2.11.2")
	// The fake answers "Fails." for a link that names no hash.
	err := c.AddMagnet(context.Background(), "magnet:?dn=x", "", client.AddOptions{Start: true})
	var ut client.UserText
	if err == nil || !errors.As(err, &ut) || errors.Is(err, client.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestAddFailureTextHoldsNoMagnetOrPasskey(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.Fail("torrents/add", 415)
	magnet := "magnet:?xt=urn:btih:2222222222222222222222222222222222222222&tr=https%3A%2F%2Ft.example%2Fa%3Fpasskey%3DSECRET"
	err := c.AddMagnet(context.Background(), magnet, "", client.AddOptions{Start: true})
	if err == nil {
		t.Fatal("expected an error")
	}
	var ut client.UserText
	if !errors.As(err, &ut) {
		t.Fatalf("not user text: %v", err)
	}
	for _, s := range []string{err.Error(), ut.UserText()} {
		if strings.Contains(s, "SECRET") || strings.Contains(s, "2222") {
			t.Errorf("leaked: %q", s)
		}
	}
}

func TestPresentAsksByLowerCaseHash(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	ok, err := c.Present(context.Background(), hUp)
	if err != nil || !ok {
		t.Fatalf("present %v err %v", ok, err)
	}
	f := one(t, srv, "torrents/info").Form
	if f.Get("hashes") != strings.ToLower(hUp) {
		t.Errorf("hashes=%q", f.Get("hashes"))
	}
	ok, err = c.Present(context.Background(), strings.Repeat("A", 40))
	if err != nil || ok {
		t.Errorf("absent: %v err %v", ok, err)
	}
}

func TestConfirmAddedAbsentIsFalseAndTagsNothing(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	ok, err := c.ConfirmAdded(context.Background(), strings.Repeat("A", 40), "TV")
	if err != nil || ok {
		t.Fatalf("got %v %v", ok, err)
	}
	if n := len(callsTo(srv, "torrents/addTags")); n != 0 {
		t.Errorf("%d addTags calls", n)
	}
}

func TestConfirmAddedTagsAndSetsTheLabel(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	ok, err := c.ConfirmAdded(context.Background(), hUp, "TV")
	if err != nil || !ok {
		t.Fatalf("got %v %v", ok, err)
	}
	f := one(t, srv, "torrents/addTags").Form
	if f.Get("hashes") != strings.ToLower(hUp) || f.Get("tags") != "agos" {
		t.Errorf("addTags form %v", f)
	}
	if tr, _ := srv.Torrent(hUp); tr.Category != "TV" || tr.Tags != "agos" {
		t.Errorf("torrent %+v", tr)
	}
}

func TestConfirmAddedDoesNotTagTwice(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.Add(fake.Torrent{Hash: hUp, Name: "x", State: "downloading", Tags: "other, agos", Category: "TV"})
	if _, err := c.ConfirmAdded(context.Background(), hUp, "TV"); err != nil {
		t.Fatal(err)
	}
	if n := len(callsTo(srv, "torrents/addTags")); n != 0 {
		t.Errorf("%d addTags calls", n)
	}
	if n := len(callsTo(srv, "torrents/setCategory")); n != 0 {
		t.Errorf("%d setCategory calls", n)
	}
}

func TestConfirmAddedTagsBestEffort(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.Fail("torrents/addTags", 500)
	ok, err := c.ConfirmAdded(context.Background(), hUp, "")
	if err != nil || !ok {
		t.Fatalf("got %v %v", ok, err)
	}
	srv.Fail("torrents/addTags", 409)
	if ok, err = c.ConfirmAdded(context.Background(), hUp, ""); err != nil || !ok {
		t.Fatalf("409: got %v %v", ok, err)
	}
}

func TestConfirmAddedStillReportsNoAnswerFromTheLookup(t *testing.T) {
	c, srv := rigAt(t, "2.11.2")
	srv.Fail("torrents/info", 503)
	if _, err := c.ConfirmAdded(context.Background(), hUp, ""); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("got %v", err)
	}
}

// With the version unknown even after trying to read it, add says it both ways.
func TestAddWithAnUnreadableVersionSendsBothFields(t *testing.T) {
	srv := fake.New("2.11.2")
	defer srv.Close()
	srv.Fail("app/webapiVersion", 500)
	c, err := New(Config{BaseURL: srv.URL()})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddFile(context.Background(), torrentBytes, "", client.AddOptions{Start: false}); err != nil {
		t.Fatal(err)
	}
	f := one(t, srv, "torrents/add").Form
	if f.Get("paused") != "true" || f.Get("stopped") != "true" {
		t.Errorf("form %v", f)
	}
}
