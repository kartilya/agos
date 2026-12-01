package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInfoEndpoint(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	x := torrent("H1", "Show.S01")
	x.Custom["2"] = "VRS24mrker" + "https%3A%2F%2Fexample.org%2Ft%2F12%20ok"
	x.Private, x.Created, x.DownTotal = true, 1700000123, 4096
	y := torrent("H2", "Plain")
	y.Custom["2"] = "something else"
	e.add(x, y)

	var got map[string]any
	r := e.do("GET", "/api/torrents/H1/info", nil)
	r.json(t, &got)
	if r.status != 200 || got["comment"] != "https://example.org/t/12 ok" || got["private"] != true ||
		got["created"] != float64(1700000123) || got["downloaded"] != float64(4096) {
		t.Errorf("info: %d %s", r.status, r.body)
	}
	got = nil
	e.do("GET", "/api/torrents/H2/info", nil).json(t, &got)
	if got["comment"] != "" || got["private"] != false {
		t.Errorf("a torrent with no comment: %v", got)
	}
	if r := e.do("GET", "/api/torrents/GHOST/info", nil); r.status != 404 {
		t.Errorf("unknown hash: %d", r.status)
	}
}

func TestTorrentFileEndpoint(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	dir := t.TempDir()
	good := filepath.Join(dir, "H1.torrent")
	if err := os.WriteFile(good, []byte("d4:infod4:name1:xee"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "secrets.txt")
	os.WriteFile(other, []byte("no"), 0o600)

	x := torrent("H1", `Show: "S01"/x`)
	x.LoadedFile = good
	wrong := torrent("H2", "Elsewhere")
	wrong.LoadedFile = other // rtorrent names a file that is not this torrent's
	gone := torrent("H3", "Gone")
	gone.LoadedFile = filepath.Join(dir, "H3.torrent")
	// Added from data: rtorrent names no file, but keeps one in its session folder.
	raw := torrent("h4", "Raw")
	os.WriteFile(filepath.Join(dir, "H4.torrent"), []byte("d4:infod4:name1:yee"), 0o600)
	e.fake.SetSessionPath(dir + "/")
	e.add(x, wrong, gone, raw)
	if r := e.do("GET", "/api/torrents/h4/file", nil); r.status != 200 || string(r.body) != "d4:infod4:name1:yee" {
		t.Errorf("a torrent added from data: %d %q", r.status, r.body)
	}

	r := e.do("GET", "/api/torrents/H1/file", nil)
	if r.status != 200 || string(r.body) != "d4:infod4:name1:xee" || r.header.Get("Content-Type") != "application/x-bittorrent" {
		t.Fatalf("file: %d %q %v", r.status, r.body, r.header)
	}
	if cd := r.header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") || !strings.Contains(cd, "Show_ _S01__x.torrent") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	for _, h := range []string{"H2", "H3", "GHOST"} {
		if r := e.do("GET", "/api/torrents/"+h+"/file", nil); r.status != 404 || r.errText(t) == "" {
			t.Errorf("%s: %d %s", h, r.status, r.body)
		}
	}
	if r := e.do("GET", "/api/torrents/H1/file", nil, anon()); r.status != 401 {
		t.Errorf("without a session: %d", r.status)
	}
}
