package rt

import (
	"errors"
	"testing"
)

func TestParentDir(t *testing.T) {
	single := Torrent{Dir: "/data/Media/Movies", BasePath: "/data/Media/Movies/Film.mkv"}
	if got := single.ParentDir(); got != "/data/Media/Movies" {
		t.Errorf("single-file ParentDir = %q", got)
	}
	multi := Torrent{Multi: true, Dir: "/data/Media/TV/Show.S01", BasePath: "/data/Media/TV/Show.S01"}
	if got := multi.ParentDir(); got != "/data/Media/TV" {
		t.Errorf("multi-file ParentDir = %q", got)
	}
}

func TestDeriveStatus(t *testing.T) {
	cases := []struct {
		name string
		t    Torrent
		want Status
	}{
		{"hashing wins over everything", Torrent{Hashing: true, Message: "boom", Active: true}, StatusChecking},
		{"message is an error", Torrent{Message: "Tracker: [Failure reason \"Unregistered\"]", Active: true, Complete: true}, StatusError},
		{"timeout is transient", Torrent{Message: "Tracker: [Timeout was reached]", Active: true, Complete: true}, StatusSeeding},
		{"could not resolve is transient", Torrent{Message: "Tracker: [Could not resolve host name]", Active: true}, StatusDownloading},
		{"connection refused is transient", Torrent{Message: "Tracker: [Couldn't connect to server]", Active: true, Complete: true}, StatusSeeding},
		{"0.16 names the address family", Torrent{Message: "Tracker: [v4 : Couldn't connect to server]", Active: true, Complete: true}, StatusSeeding},
		{"a tracker's refusal is an error", Torrent{Message: "Tracker: [Failure reason \"Unregistered\"]", Active: true}, StatusError},
		{"active incomplete downloads", Torrent{Active: true}, StatusDownloading},
		{"active complete seeds", Torrent{Active: true, Complete: true}, StatusSeeding},
		{"inactive incomplete is stopped", Torrent{}, StatusStopped},
		{"inactive complete is stopped", Torrent{Complete: true}, StatusStopped},
	}
	for _, c := range cases {
		if got := DeriveStatus(c.t); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDataPathIgnoresAStaleBasePath(t *testing.T) {
	cases := []struct {
		name string
		t    Torrent
		want string
	}{
		{"never opened", Torrent{Dir: "/d", Name: "a"}, "/d/a"},
		{"active", Torrent{Dir: "/d", Name: "a", BasePath: "/d/a", Active: true}, "/d/a"},
		{"active, renamed on disk", Torrent{Dir: "/d", Name: "a", BasePath: "/d/b", Active: true}, "/d/b"},
		{"closed, directory moved", Torrent{Dir: "/e", Name: "a", BasePath: "/d/a"}, "/e/a"},
		{"closed, multi, directory moved", Torrent{Dir: "/e/m", Name: "m", Multi: true, BasePath: "/d/m"}, "/e/m"},
		{"closed, unchanged", Torrent{Dir: "/d", Name: "a", BasePath: "/d/a"}, "/d/a"},
		{"closed, no directory", Torrent{BasePath: "/d/a"}, "/d/a"},
	}
	for _, c := range cases {
		if got := c.t.DataPath(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The rule removing and moving data share: the data path is the torrent's
// own only if its last part is exactly the torrent's name and it sits in the
// folder the torrent was saved in.
func TestOwnDataPath(t *testing.T) {
	cases := []struct {
		name string
		t    Torrent
		want string
		err  error
	}{
		{"a single file", Torrent{Name: "a.mkv", Dir: "/d", BasePath: "/d/a.mkv", Active: true}, "/d/a.mkv", nil},
		{"a folder", Torrent{Name: "S", Dir: "/d/S", BasePath: "/d/S", Multi: true, Active: true}, "/d/S", nil},
		{"a folder with a trailing slash", Torrent{Name: "S", Dir: "/d/S/", Multi: true}, "/d/S", nil},
		{"repointed at a folder of other files", Torrent{Name: "S", Dir: "/data/Movies", BasePath: "/data/Movies", Multi: true, Active: true}, "", ErrNotNamed},
		{"differs only by case", Torrent{Name: "S", Dir: "/d/s", Multi: true}, "", ErrNotNamed},
		{"a name with a trailing slash", Torrent{Name: "S/", Dir: "/d/S", Multi: true}, "", ErrNotNamed},
		{"a file under another name", Torrent{Name: "a", Dir: "/d", BasePath: "/d/b", Active: true}, "", ErrNotNamed},
		{"outside the folder it was saved in", Torrent{Name: "a", Dir: "/d", BasePath: "/e/a", Active: true}, "", ErrMisplaced},
		{"unknown", Torrent{Name: "a"}, "", ErrNoDataPath},
		{"relative", Torrent{Name: "a", BasePath: "d/a"}, "", ErrNoDataPath},
		{"the root", Torrent{Name: "", Dir: "/", Multi: true}, "", ErrNoDataPath},
	}
	for _, c := range cases {
		got, err := c.t.OwnDataPath()
		if got != c.want || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%s: %q %v, want %q %v", c.name, got, err, c.want, c.err)
		}
	}
}
