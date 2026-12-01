package mover

import (
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
)

func TestDestination(t *testing.T) {
	s := Settings{Enabled: true, Base: "/media", Overrides: map[string]string{"Docs": "/archive/docs", "Odd": "/elsewhere"}}
	for _, tc := range []struct {
		label  string
		want   string
		wantOK bool
	}{
		{"TV", "/media/TV", true},
		{"  TV  ", "/media/TV", true},
		{"Séries & Films 2", "/media/Séries & Films 2", true},
		{"Docs", "/archive/docs", true}, // an override may be outside Base
		{"Odd", "/elsewhere", true},     // ditto
		{"...", "/media/...", true},     // a name like any other
		{"", "", false},
		{"   ", "", false},
		{".", "", false},
		{"..", "", false},
		{" .. ", "", false},
		{"a/b", "", false},
		{"../x", "", false},
		{`a\b`, "", false},
		{"a\x00b", "", false},
		{".agos-moving-abc", "", false},
	} {
		got, ok, reason := Destination(tc.label, s)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("Destination(%q) = %q, %v (%s); want %q, %v", tc.label, got, ok, reason, tc.want, tc.wantOK)
		}
		if !ok && reason == "" {
			t.Errorf("Destination(%q) refused without a reason", tc.label)
		}
		if strings.ContainsAny(reason, "\n") {
			t.Errorf("reason %q is not plain", reason)
		}
	}
	// An unsafe label is refused even if an override is named for it.
	bad := Settings{Base: "/media", Overrides: map[string]string{"a/b": "/x", "..": "/y"}}
	for _, l := range []string{"a/b", ".."} {
		if _, ok, _ := Destination(l, bad); ok {
			t.Errorf("override rescued unsafe label %q", l)
		}
	}
}

func TestDestinationNeedsAUsableBaseOrOverride(t *testing.T) {
	for _, base := range []string{"", "relative/dir", "/"} {
		if d, ok, reason := Destination("TV", Settings{Base: base}); ok || reason == "" {
			t.Errorf("base %q gave %q, %v, %q", base, d, ok, reason)
		}
	}
	// A base with a trailing slash or dots is cleaned.
	if d, ok, _ := Destination("TV", Settings{Base: "/media/x/../y/"}); !ok || d != "/media/y/TV" {
		t.Errorf("cleaned base: %q, %v", d, ok)
	}
	// An override must itself be an absolute folder.
	for _, o := range []string{"relative", "", "/"} {
		if _, ok, _ := Destination("TV", Settings{Base: "/media", Overrides: map[string]string{"TV": o}}); ok {
			t.Errorf("override %q accepted", o)
		}
	}
}

func torrentIn(dir, label string) client.Torrent {
	return client.Torrent{Hash: "H", Name: "Show", Label: label, Dir: dir, BasePath: dir + "/Show", Complete: true}
}

func TestEligible(t *testing.T) {
	s := Settings{Enabled: true, Base: "/media"}
	const dl = "/data/dl"
	ok := torrentIn(dl, "TV")
	if !Eligible(ok, dl, s) {
		t.Fatal("a finished, labelled torrent in the download folder is eligible")
	}
	multi := torrentIn(dl, "TV")
	multi.Multi, multi.Dir = true, dl+"/Show"
	if !Eligible(multi, dl, s) {
		t.Error("a multi-file torrent in the download folder is eligible")
	}

	off := s
	off.Enabled = false
	mod := func(f func(*client.Torrent)) client.Torrent { x := torrentIn(dl, "TV"); f(&x); return x }
	for name, tc := range map[string]struct {
		t client.Torrent
		s Settings
	}{
		"disabled":     {ok, off},
		"incomplete":   {mod(func(x *client.Torrent) { x.Complete = false }), s},
		"hashing":      {mod(func(x *client.Torrent) { x.Hashing = true }), s},
		"unlabelled":   {mod(func(x *client.Torrent) { x.Label = "" }), s},
		"unsafe label": {mod(func(x *client.Torrent) { x.Label = "a/b" }), s},
		"elsewhere":    {torrentIn("/data/other", "TV"), s},
		"already home": {torrentIn(dl, "TV"), Settings{Enabled: true, Base: "/media", Overrides: map[string]string{"TV": dl}}},
	} {
		if Eligible(tc.t, dl, tc.s) {
			t.Errorf("%s: eligible", name)
		}
	}
	// Trailing slashes in the download folder don't matter.
	if !Eligible(ok, dl+"/", s) {
		t.Error("download folder with a trailing slash")
	}
	if Eligible(ok, "", s) {
		t.Error("an unknown download folder made it eligible")
	}
}
