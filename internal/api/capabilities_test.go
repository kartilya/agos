package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/client"
	qfake "getagos.app/agos/internal/qbit/fake"
)

const notAvailable = "Not available with qBittorrent."

type clientBlock struct {
	Client struct {
		Kind string
		Name string
		Can  client.Capabilities
	}
}

func TestMeNamesTheClientBeforeSignIn(t *testing.T) {
	e := newEnv(t)
	var got clientBlock
	r := e.do("GET", "/api/me", nil, anon())
	r.json(t, &got)
	if r.status != 200 || got.Client.Kind != "rtorrent" || got.Client.Name != "rtorrent" ||
		got.Client.Can != (client.Capabilities{Mover: true, Unstick: true, RutorrentImport: true, Disks: true, TrackerToggle: true, TorrentFile: true, Comment: true}) {
		t.Errorf("rtorrent: %d %s", r.status, r.body)
	}

	q := newQbitEnv(t)
	got = clientBlock{}
	r = q.do("GET", "/api/me", nil, anon())
	r.json(t, &got)
	if r.status != 200 || got.Client.Kind != "qbittorrent" || got.Client.Name != "qBittorrent" ||
		got.Client.Can.Mover || got.Client.Can.Unstick || got.Client.Can.RutorrentImport || got.Client.Can.Disks || got.Client.Can.TrackerToggle || !got.Client.Can.Comment {
		t.Errorf("qbittorrent: %d %s", r.status, r.body)
	}
	if !strings.Contains(string(r.body), `"can":{"mover":false,`) {
		t.Errorf("the capabilities are not under can: %s", r.body)
	}
}

func TestEachGuardedRouteAnswersNotAvailableWithQbittorrent(t *testing.T) {
	q := newQbitEnvWith(t, func(f *qfake.Server) { f.Fail("app/webapiVersion", 500) }) // the version stays unread, so the export is off
	q.signIn()
	q.add()
	tests := []struct {
		name, method, path string
		body               any
	}{
		{"mover read", "GET", "/api/mover", nil},
		{"mover save", "PUT", "/api/mover", map[string]any{}},
		{"import read", "POST", "/api/import/rutorrent/read", map[string]any{"path": "/x"}},
		{"import run", "POST", "/api/import/rutorrent", map[string]any{"path": "/x"}},
		{"tracker switch", "PUT", "/api/torrents/" + qbitHash + "/trackers/0", map[string]any{"url": "http://t/a", "enabled": false}},
		{"torrent file", "GET", "/api/torrents/" + qbitHash + "/file", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := q.do(tc.method, tc.path, tc.body)
			if r.status != 404 || r.errText(t) != notAvailable {
				t.Errorf("%s %s: %d %s", tc.method, tc.path, r.status, r.body)
			}
		})
	}
}

func TestGuardedRoutesWaitForASession(t *testing.T) {
	q := newQbitEnv(t)
	if r := q.do("GET", "/api/mover", nil, anon()); r.status != 401 {
		t.Errorf("signed out: %d %s", r.status, r.body)
	}
}

func TestGuardedRoutesStillWorkWithRtorrent(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.add(torrent("AA", "x.mkv"))
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/mover"},
		{"POST", "/api/import/rutorrent/read"},
		{"GET", "/api/torrents/AA/file"},
		{"PUT", "/api/torrents/AA/trackers/0"},
	} {
		var body any
		if tc.method != "GET" {
			body = map[string]any{}
		}
		r := e.do(tc.method, tc.path, body)
		if strings.Contains(string(r.body), "Not available") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, r.status, r.body)
		}
	}
}

func TestTheTorrentFileLinkIsOffForAnOldQbittorrent(t *testing.T) {
	q := newQbitEnvWith(t, func(f *qfake.Server) { f.Fail("app/webapiVersion", 500) })
	q.signIn()
	q.add()
	// The version could not be read, so it is unknown and the export (2.8.11) is off.
	r := q.do("GET", "/api/torrents/"+qbitHash+"/file", nil)
	if r.status != 404 || r.errText(t) != notAvailable {
		t.Errorf("%d %s", r.status, r.body)
	}
	q.fake.Fail("app/webapiVersion", 0)
	if err := q.client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	q.fake.SetExport(qbitHash, []byte("d4:infod4:name1:xee"))
	r = q.do("GET", "/api/torrents/"+qbitHash+"/file", nil)
	if r.status != 200 {
		t.Errorf("after Connect: %d %s", r.status, r.body)
	}
}

func TestSettingsGiveTheClientAddressWithoutCredentials(t *testing.T) {
	q := newQbitEnv(t, func(d *Deps) { d.ClientAddress = "http://user:secret@host.example:8080/qbt?token=abc#frag" })
	q.signIn()
	var got map[string]any
	q.do("GET", "/api/settings", nil).json(t, &got)
	if got["clientAddress"] != "http://host.example:8080/qbt" {
		t.Errorf("clientAddress = %v", got["clientAddress"])
	}
	if _, ok := got["rtorrent"]; ok {
		t.Errorf("the rtorrent key is for rtorrent only: %v", got)
	}
	r := q.do("PUT", "/api/settings", map[string]any{"clientAddress": "x"})
	if r.status != 400 {
		t.Errorf("clientAddress must stay read-only: %d %s", r.status, r.body)
	}
	for _, body := range [][]byte{q.do("GET", "/api/settings", nil).body, q.do("GET", "/api/me", nil).body} {
		if bytes.Contains(body, []byte("secret")) || bytes.Contains(body, []byte("user:")) {
			t.Errorf("credentials in %s", body)
		}
	}
}

func TestSettingsKeepTheRtorrentKeyForRtorrent(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.ClientAddress = "unix:/run/rtorrent.sock" })
	e.signIn()
	var got map[string]any
	e.do("GET", "/api/settings", nil).json(t, &got)
	if got["rtorrent"] != "unix:/run/rtorrent.sock" || got["clientAddress"] != "unix:/run/rtorrent.sock" {
		t.Errorf("settings = %v", got)
	}
	if _, ok := got["autoManagement"]; ok {
		t.Errorf("autoManagement is for qBittorrent: %v", got)
	}
}

func TestSettingsReportAutoManagementOnlyWhenKnown(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	var got map[string]any
	q.do("GET", "/api/settings", nil).json(t, &got)
	if _, ok := got["autoManagement"]; ok {
		t.Errorf("unknown must be absent: %v", got)
	}
	for _, on := range []bool{true, false} {
		q.fake.SetPreferences(map[string]any{"auto_tmm_enabled": on})
		got = nil
		q.do("GET", "/api/settings", nil).json(t, &got)
		if got["autoManagement"] != on {
			t.Errorf("autoManagement = %v, want %v", got["autoManagement"], on)
		}
	}
}

func TestLabelRuleIsTheClients(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	// A comma is fine in a category and refused in an rtorrent label.
	if r := q.do("PUT", "/api/settings", map[string]any{"attention.excludeLabel": "TV, kids"}); r.status != 200 {
		t.Errorf("qBittorrent category with a comma: %d %s", r.status, r.body)
	}
	if r := q.do("PUT", "/api/settings", map[string]any{"attention.excludeLabel": ""}); r.status != 200 {
		t.Errorf("an empty label means none: %d %s", r.status, r.body)
	}
	if r := q.do("PUT", "/api/settings", map[string]any{"attention.excludeLabel": `a\b`}); r.status != 400 || strings.Contains(r.errText(t), "rtorrent") {
		t.Errorf("a backslash: %d %s", r.status, r.body)
	}
	e := newEnv(t)
	e.signIn()
	if r := e.do("PUT", "/api/settings", map[string]any{"attention.excludeLabel": "TV, kids"}); r.status != 400 ||
		r.errText(t) != "That label can't be used: it has a character rtorrent doesn't allow in labels." {
		t.Errorf("rtorrent: %d %s", r.status, r.body)
	}
}

func TestHomeHasNoDisksWhenTheClientHasNone(t *testing.T) {
	var disks stubDisks
	q := newQbitEnv(t, func(d *Deps) { d.Disks = &disks })
	q.signIn()
	now := q.clock.Now().Unix()
	disks.list = []attention.Disk{{Path: "/data", Total: 1000, Free: 40, CheckedAt: now, LowSince: now - 30}}
	h := q.home()
	if len(h.Disks) != 0 {
		t.Errorf("disks = %+v", h.Disks)
	}
	for _, i := range h.Attention {
		if i.Kind == "disk_low" {
			t.Errorf("disk_low item: %+v", i)
		}
	}
}

func TestAnErrorTorrentWithNoMessageNamesTheClient(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	q.fake.Add(qfake.Torrent{Hash: "11" + qbitHash[2:], Name: "Broken", State: "error", SavePath: "/dl", AddedOn: 1_700_000_000})
	q.add()
	h := q.home()
	var reason string
	for _, i := range h.Attention {
		if i.Kind == "torrent_error" {
			reason = i.Reason
		}
	}
	if reason != "qBittorrent reports an error" {
		t.Errorf("reason = %q (%+v)", reason, h.Attention)
	}
}

func TestHomeNamesTheClientWhenItIsSilent(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	q.fake.Slow(2 * time.Second)
	q.store.Poll(context.Background())
	q.clock.Advance(time.Minute)
	h := q.home()
	var got attention.Item
	for _, i := range h.Attention {
		if i.Kind == attention.KindUnreachable {
			got = i
		}
	}
	if got.Name != "qBittorrent" || !strings.HasPrefix(got.Reason, "qBittorrent hasn't answered for ") {
		t.Errorf("unreachable item = %+v", got)
	}
}

func TestQbittorrentActionsWorkWithoutAMover(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	q.add()
	// A label is a plain category change.
	r, ups := q.postAction(map[string]any{"kind": "label", "hashes": []string{qbitHash}, "label": "TV"})
	if r.status != 202 || len(ups) != 1 || ups[0].State != "done" {
		t.Fatalf("label: %d %s %+v", r.status, r.body, ups)
	}
	if tr, _ := q.fake.Torrent(qbitHash); tr.Category != "TV" {
		t.Errorf("category = %q", tr.Category)
	}
	// Anything that is the mover's is not available.
	for _, a := range []map[string]any{
		{"kind": "moveTo", "hashes": []string{qbitHash}, "dir": "/x"},
		{"kind": "retry", "hashes": []string{qbitHash}},
		{"kind": "undo", "token": "t"},
	} {
		r := q.do("POST", "/api/actions", a)
		if r.status != 404 || r.errText(t) != notAvailable {
			t.Errorf("%v: %d %s", a["kind"], r.status, r.body)
		}
	}
	// A recheck needs no stuck-check watcher.
	if r, ups := q.postAction(map[string]any{"kind": "recheck", "hashes": []string{qbitHash}}); r.status != 202 || len(ups) != 1 || ups[0].State != "done" {
		t.Errorf("recheck: %d %s %+v", r.status, r.body, ups)
	}
}

func TestQbittorrentErrorsNameQbittorrent(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	q.add()

	q.fake.Slow(2 * time.Second)
	for _, p := range []string{"files", "peers", "trackers", "info"} {
		r := q.do("GET", "/api/torrents/"+qbitHash+"/"+p, nil)
		if r.status != 503 || r.errText(t) != "qBittorrent hasn't answered" {
			t.Errorf("%s slow: %d %s", p, r.status, r.body)
		}
	}
	r := q.do("POST", "/api/torrents/"+qbitHash+"/trackers", map[string]any{"url": "http://tracker.example/announce"})
	if r.status != 503 || r.errText(t) != "qBittorrent hasn't answered. Try again in a moment." {
		t.Errorf("tracker slow: %d %s", r.status, r.body)
	}
	if r := q.do("PUT", "/api/limits", map[string]any{"down": 10, "up": 10}); r.status != 503 || !strings.HasPrefix(r.errText(t), "qBittorrent hasn't answered") {
		t.Errorf("limits slow: %d %s", r.status, r.body)
	}
	q.fake.Slow(0)

	q.fake.Fail("torrents/addTrackers", 409)
	r = q.do("POST", "/api/torrents/"+qbitHash+"/trackers", map[string]any{"url": "http://tracker.example/announce"})
	if r.status != 502 || r.errText(t) != "qBittorrent couldn't make that change." {
		t.Errorf("tracker refused: %d %s", r.status, r.body)
	}
	q.fake.Fail("torrents/files", 409)
	r = q.do("GET", "/api/torrents/"+qbitHash+"/files", nil)
	if r.status != 502 || r.errText(t) != "qBittorrent couldn't give that list." {
		t.Errorf("files refused: %d %s", r.status, r.body)
	}
}

// Every route the server registers, run against a qBittorrent client with no
// mover, disk source or stuck-check watcher, answers without a panic. A panic
// in a handler closes the connection, which the client reports as an error.
func TestNoRouteBreaksForWantOfAWorkerWithQbittorrent(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	q.add()
	if len(q.server.routes) < 40 {
		t.Fatalf("only %d routes registered", len(q.server.routes))
	}
	// A rule that stops what finished long ago, and the card it shows.
	rule := q.newRule(`{"name":"Old TV, stopped","sentence":{"label":"TV","state":"finished","age":{"clock":"finished","op":"more","n":3,"unit":"weeks"}},"action":"stop"}`)
	q.newRule(oldTV) // its card works out what removing the data frees on the download disk
	fp := q.cardFingerprint(rule)
	if fp == "" {
		t.Fatal("the rule has no card")
	}
	sub := strings.NewReplacer("{hash}", qbitHash, "{id}", formatInt(rule), "{item}", "1", "{index}", "0")
	hash := []string{qbitHash}
	bodies := map[string][]any{
		"POST /api/actions": {
			map[string]any{"kind": "start", "hashes": hash},
			map[string]any{"kind": "stop", "hashes": hash},
			map[string]any{"kind": "recheck", "hashes": hash},
			map[string]any{"kind": "announce", "hashes": hash},
			map[string]any{"kind": "label", "hashes": hash, "label": "Movies"},
			map[string]any{"kind": "moveTo", "hashes": hash, "dir": "/x"},
			map[string]any{"kind": "retry", "hashes": hash},
			map[string]any{"kind": "undo", "token": "t"},
			map[string]any{"kind": "remove", "hashes": hash, "withData": true},
		},
		"POST /api/rules/{id}/run":                  {map[string]any{"fingerprint": fp}},
		"POST /api/rules/{id}/snooze":               {map[string]any{"fingerprint": fp}},
		"PUT /api/torrents/{hash}/files/priority":   {map[string]any{"all": true, "priority": 1}},
		"POST /api/torrents/{hash}/trackers":        {map[string]any{"url": "http://tracker.example/a"}},
		"PUT /api/torrents/{hash}/trackers/{index}": {map[string]any{"url": "http://tracker.example/a", "enabled": false}},
		"PUT /api/limits":                           {map[string]any{"down": 1, "up": 1}},
		"PUT /api/settings":                         {map[string]any{"disk.minFreePercent": 5}},
	}
	hc := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, route := range q.server.routes {
		method, path, ok := strings.Cut(route, " ")
		if !ok {
			continue
		}
		switch route {
		case "POST /api/logout", "POST /api/setup", "POST /api/login", "POST /api/password":
			continue // these end or change the session the walk uses
		}
		tries := bodies[route]
		if tries == nil {
			tries = []any{nil, map[string]any{}}
		}
		for _, body := range tries {
			var rd io.Reader
			if method != "GET" && body != nil {
				raw, _ := json.Marshal(body)
				rd = bytes.NewReader(raw)
			}
			req, err := http.NewRequest(method, q.srv.URL+sub.Replace(path), rd)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Agos", "1")
			req.AddCookie(q.cookie)
			res, err := hc.Do(req)
			if err != nil {
				if route == "GET /api/events" && strings.Contains(err.Error(), "Timeout") {
					continue
				}
				t.Errorf("%s %v: %v", route, body, err)
				continue
			}
			res.Body.Close()
			if res.StatusCode >= 500 && res.StatusCode != http.StatusBadGateway && res.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("%s %v: status %d", route, body, res.StatusCode)
			}
		}
	}
}

func TestAddRefusalsNameTheClient(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	data, _ := makeTorrent("Huge", 128<<20)
	r, res := q.postAdd(file("huge.torrent", data))
	if r.status != 200 || len(res) != 1 || res[0].Reason != "Too large for qBittorrent" {
		t.Errorf("too large: %d %s", r.status, r.body)
	}
	small, _ := makeTorrent("Small", 10)
	// A comma is allowed in a category.
	if r, res := q.postAdd(file("s.torrent", small), field("label", "TV, kids")); r.status != 200 || len(res) != 1 || res[0].Outcome != "added" {
		t.Errorf("category with a comma: %d %s", r.status, r.body)
	}
	if r, _ := q.postAdd(file("s.torrent", small), field("label", `a\b`)); r.status != 400 || strings.Contains(r.errText(t), "rtorrent") || strings.Contains(r.errText(t), "braces") {
		t.Errorf("bad category: %d %s", r.status, r.body)
	}
}

func TestFollowedShowLabelsUseTheClientsRule(t *testing.T) {
	const rtText = "A label can't contain a comma, semicolon, quote, backslash, brace, dollar sign or control character."
	label := func(l string) map[string]any {
		return map[string]any{"name": "Severance", "enabled": true, "spec": spec("severance", func(m map[string]any) { m["label"] = l })}
	}
	e := newEnv(t)
	e.signIn()
	if r := e.do("POST", "/api/shows", label("TV, kids")); r.status != 400 || r.errText(t) != rtText {
		t.Errorf("rtorrent create: %d %s", r.status, r.body)
	}

	q := newQbitEnv(t)
	q.signIn()
	r := q.do("POST", "/api/shows", label("TV, kids"))
	if r.status != 201 {
		t.Fatalf("qBittorrent create: %d %s", r.status, r.body)
	}
	var s struct{ ID int64 }
	r.json(t, &s)
	if r := q.do("PUT", "/api/shows/"+formatInt(s.ID), label("Kids, TV")); r.status != 200 {
		t.Errorf("qBittorrent edit: %d %s", r.status, r.body)
	}
	if r := q.do("POST", "/api/shows", label(`a\b`)); r.status != 400 || r.errText(t) != "That label can't be used." {
		t.Errorf("qBittorrent bad category: %d %s", r.status, r.body)
	}
}

func TestUndoWithoutAMoverIsNotAvailableWhateverTheBody(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	r := q.do("POST", "/api/actions", map[string]any{"kind": "undo"})
	if r.status != 404 || r.errText(t) != notAvailable {
		t.Errorf("%d %s", r.status, r.body)
	}
}

func TestTheTorrentFileRefusalNamesNoSessionFolderForQbittorrent(t *testing.T) {
	q := newQbitEnv(t)
	q.signIn()
	q.add()
	if err := q.client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	// No export is set, so the client has no file for it.
	r := q.do("GET", "/api/torrents/"+qbitHash+"/file", nil)
	if r.status != 404 || r.errText(t) != "Agos couldn't get the .torrent file from qBittorrent." {
		t.Errorf("qBittorrent: %d %s", r.status, r.body)
	}
}
