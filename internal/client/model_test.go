package client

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

func TestSharedFolder(t *testing.T) {
	all := []Torrent{
		{Hash: "A", BasePath: "/d/Show"},
		{Hash: "B", BasePath: "/d/Show 2"},
		{Hash: "C", BasePath: "/d/Pack/Ep1"},
	}
	for _, tc := range []struct {
		files, hash string
		want        bool
	}{
		{"/d/Show", "A", false},      // only itself
		{"/d/Show", "X", true},       // equal
		{"/d/Pack", "X", true},       // contains another
		{"/d/Pack/Ep1/x", "X", true}, // inside another
		{"/d/Show 2", "A", true},     // B
		{"/d/Show 3", "A", false},    // whole components only
		{"/d/Sho", "A", false},
	} {
		if got := SharedFolder(tc.files, tc.hash, all); got != tc.want {
			t.Errorf("SharedFolder(%q, %q) = %v, want %v", tc.files, tc.hash, got, tc.want)
		}
	}
}

// A closed download has no base path; its place is worked out from the
// directory, name and multi-file flag, and a torrent whose place can't be
// worked out blocks every shared-folder check instead of being skipped.
func TestSharedFolderSeesClosedTorrentsAndFailsClosed(t *testing.T) {
	closedMulti := Torrent{Hash: "M", Name: "Pack", Dir: "/d/Pack", Multi: true}
	closedSingle := Torrent{Hash: "S", Name: "f.mkv", Dir: "/d"}
	if closedMulti.DataPath() != "/d/Pack" || closedSingle.DataPath() != "/d/f.mkv" {
		t.Fatalf("DataPath: %q %q", closedMulti.DataPath(), closedSingle.DataPath())
	}
	if (Torrent{Hash: "X", BasePath: "/a/b/"}).DataPath() != "/a/b" {
		t.Error("BasePath is used, cleaned, when present")
	}
	all := []Torrent{closedMulti, closedSingle}
	if !SharedFolder("/d/Pack/sub", "X", all) || !SharedFolder("/d/f.mkv", "X", all) {
		t.Error("a closed torrent's files were not seen")
	}
	if SharedFolder("/d/Other", "X", all) {
		t.Error("an unrelated folder counted as shared")
	}
	unknown := append(all, Torrent{Hash: "U"})
	if !SharedFolder("/d/Other", "X", unknown) {
		t.Error("a torrent with no known data path must make the check refuse")
	}
	if SharedFolder("/d/Other", "U", all) {
		t.Error("the torrent itself is never its own neighbour")
	}
}
