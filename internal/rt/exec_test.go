package rt

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

// A name made of everything a shell would act on.
const nasty = "/data/a \"b\" $(c) `d` 'e'\nf"

func executeCalls(srv *fake.Server) []fake.Call {
	var out []fake.Call
	for _, c := range srv.CallLog() {
		switch c.Method {
		case "execute.throw", "execute.capture", "execute.capture_nothrow", "execute.throw.bg":
			out = append(out, c)
		}
	}
	return out
}

func TestHelpersPassNamesAsSingleArguments(t *testing.T) {
	for _, name := range []string{nasty, "/data/-rf", "/data/a b"} {
		c, srv := newClient(t)
		srv.FS.WriteFile(name, 10)

		ok, err := c.Exists(bg, name)
		if err != nil || !ok {
			t.Fatalf("Exists(%q) = %v, %v", name, ok, err)
		}
		dst := "/data/moved"
		if err := c.RenameNoClobber(bg, name, dst); err != nil {
			t.Fatalf("RenameNoClobber(%q): %v", name, err)
		}
		if srv.FS.Exists(name) || !srv.FS.Exists(dst) {
			t.Fatalf("%q was not moved", name)
		}
		if err := c.RenameNoClobber(bg, dst, name); err != nil {
			t.Fatal(err)
		}
		if err := c.RemoveTree(bg, name); err != nil {
			t.Fatalf("RemoveTree(%q): %v", name, err)
		}
		if srv.FS.Exists(name) {
			t.Fatalf("%q survived RemoveTree", name)
		}

		// Every path went out as one string parameter, byte for byte, and
		// after "--", with the program and its flags as separate parameters.
		seen := 0
		for _, call := range executeCalls(srv) {
			for i, a := range call.Args {
				if a == name {
					seen++
					if !slices.Contains(call.Args[:i], any("--")) {
						t.Errorf("%s: name not after --: %#v", call.Method, call.Args)
					}
				}
			}
		}
		if seen == 0 {
			t.Errorf("%q never reached rtorrent as one argument", name)
		}
	}
}

func TestHelpersSendExactProgramShapes(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.Mount("/data", 1)
	srv.FS.SetDisk("/data", 1000, 400)
	srv.FS.WriteFile("/data/a", 1)

	c.Exists(bg, "/data/a")
	c.Device(bg, "/data/a")
	c.MkdirAll(bg, "/data/x/y")
	c.RenameNoClobber(bg, "/data/a", "/data/b")
	c.DiskUsage(bg, "/data")
	c.RemoveTree(bg, "/data/b")
	want := []fake.Call{
		call("execute.capture_nothrow", []any{"", "stat", "-c", "%n", "--", "/data/a"}...),
		call("execute.capture", []any{"", "stat", "-c", "%d", "--", "/data/a"}...),
		call("execute.throw", []any{"", "mkdir", "-p", "--", "/data/x/y"}...),
		call("execute.capture", []any{"", "stat", "-c", "%d", "--", "/data"}...),
		call("execute.capture", []any{"", "stat", "-c", "%d", "--", "/data"}...),
		call("execute.capture", []any{"", "findmnt", "-n", "-o", "TARGET", "-T", "/data"}...),
		call("execute.capture", []any{"", "findmnt", "-n", "-o", "TARGET", "-T", "/data"}...),
		call("execute.capture_nothrow", []any{"", "stat", "-c", "%n", "--", "/data/b"}...),
		call("execute.throw", []any{"", "mv", "-nT", "--", "/data/a", "/data/b"}...),
		call("execute.capture_nothrow", []any{"", "stat", "-c", "%n", "--", "/data/a"}...),
		call("execute.capture_nothrow", []any{"", "stat", "-c", "%n", "--", "/data/b"}...),
		call("execute.capture", []any{"", "df", "-Pk", "--", "/data"}...),
		call("execute.throw", []any{"", "rm", "-rf", "--", "/data/b"}...),
	}
	got := executeCalls(srv)
	if len(got) != len(want) {
		t.Fatalf("got %d calls:\n%#v", len(got), got)
	}
	for i := range want {
		if want[i].Method != got[i].Method || len(want[i].Args) != len(got[i].Args) {
			t.Errorf("call %d: got %#v want %#v", i, got[i], want[i])
			continue
		}
		for j := range want[i].Args {
			if want[i].Args[j] != got[i].Args[j] {
				t.Errorf("call %d: got %#v want %#v", i, got[i], want[i])
			}
		}
	}
}

func TestExistsTellsMissingFromAnError(t *testing.T) {
	c, srv := newClient(t)
	if ok, err := c.Exists(bg, "/data/none"); ok || err != nil {
		t.Errorf("missing: %v, %v", ok, err)
	}
	srv.Fail("execute.capture_nothrow", "rtorrent is unhappy")
	if ok, err := c.Exists(bg, "/data/none"); ok || err == nil {
		t.Errorf("an rtorrent fault must be an error, got %v, %v", ok, err)
	}
	if _, err := c.Exists(bg, "relative"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("relative path: %v", err)
	}
}

func TestDevice(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.Mount("/data/Movies", 7)
	srv.FS.MkdirAll("/data/TV")
	if d, err := c.Device(bg, "/data/Movies"); err != nil || d != "7" {
		t.Errorf("Device = %q, %v", d, err)
	}
	if _, err := c.Device(bg, "/data/none"); err == nil {
		t.Error("Device of a missing path should be an error")
	}
}

func TestRenameNoClobberRefusesAnExistingDestination(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/a", 1)
	srv.FS.WriteFile("/data/b", 2)
	err := c.RenameNoClobber(bg, "/data/a", "/data/b")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v", err)
	}
	if !srv.FS.Exists("/data/a") || !srv.FS.Exists("/data/b") {
		t.Error("something moved")
	}
	if n, _ := srv.FS.Size("/data/b"); n != 2 {
		t.Error("destination was overwritten")
	}
	// A destination that is a directory is also refused, not moved into.
	srv.FS.MkdirAll("/data/dir")
	if err := c.RenameNoClobber(bg, "/data/a", "/data/dir"); !errors.Is(err, ErrExists) {
		t.Errorf("dir destination: %v", err)
	}
	if !srv.FS.Exists("/data/a") {
		t.Error("moved into the directory")
	}
}

func TestRenameNoClobberRefusesToCrossDevicesBeforeRunningAnything(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.Mount("/data/TV", 1)
	srv.FS.Mount("/data/Movies", 2)
	srv.FS.WriteFile("/data/TV/a", 1)
	err := c.RenameNoClobber(bg, "/data/TV/a", "/data/Movies/a")
	if !errors.Is(err, ErrCrossDevice) {
		t.Fatalf("err = %v", err)
	}
	for _, call := range executeCalls(srv) {
		if call.Args[1] == "mv" {
			t.Error("mv was run")
		}
	}
	if !srv.FS.Exists("/data/TV/a") {
		t.Error("source gone")
	}
}

func TestRenameNoClobberChecksTheResult(t *testing.T) {
	// The fake refuses a cross-device mv itself; prove the client would not
	// notice by skipping its own check: a failing mv is an error.
	c, srv := newClient(t)
	if err := c.RenameNoClobber(bg, "/data/missing", "/data/x"); err == nil {
		t.Error("missing source accepted")
	}
	srv.FS.WriteFile("/data/a", 1)
	if err := c.RenameNoClobber(bg, "/data/a", "/data/nodir/b"); err == nil {
		t.Error("missing destination parent accepted")
	}
}

func TestMkdirAll(t *testing.T) {
	c, srv := newClient(t)
	if err := c.MkdirAll(bg, "/data/a/b/c"); err != nil {
		t.Fatal(err)
	}
	if !srv.FS.IsDir("/data/a/b/c") {
		t.Error("not made")
	}
	srv.FS.WriteFile("/data/file", 1)
	if err := c.MkdirAll(bg, "/data/file/sub"); err == nil {
		t.Error("a file in the way should fail")
	}
}

func TestRemoveTreeRefusals(t *testing.T) {
	c, srv := newClient(t)
	c.Protect("/data/Media")
	c.Protect("/srv/keep/", "/data/Media/TV/Show")
	for _, p := range []string{
		"", "/", "relative/x", "x", "./x/y", "-rf",
		"/data", "/data/", "/data/../", "/a/b/..", "/data/..", "//",
		"/data/Media", "/data/Media/", "/data/Media/../Media", "/data/./Media",
		"/srv/keep", "/data/Media/TV/Show", "/data/Media/TV/Show//",
		"/srv", // a parent of a protected path
		"/data/Media/TV", "/data/Media/TV/../TV",
	} {
		if err := c.RemoveTree(bg, p); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("RemoveTree(%q) = %v, want ErrUnsafePath", p, err)
		}
	}
	if got := executeCalls(srv); len(got) != 0 {
		t.Errorf("%d calls were made for refused paths: %#v", len(got), got)
	}
}

func TestRemoveTreeAllowsOrdinaryPaths(t *testing.T) {
	c, srv := newClient(t)
	c.Protect("/data/Media")
	srv.FS.WriteFile("/data/Media/TV/Show/e01.mkv", 1)
	srv.FS.WriteFile("/data/Media/TV/Show2/e01.mkv", 1)
	srv.FS.WriteFile("/data/other/x", 1)
	// Inside a protected path is the normal case; so is a cleaned path.
	if err := c.RemoveTree(bg, "/data/Media/TV/Show/"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveTree(bg, "/data/Media/TV/Show2/../Show2/e01.mkv"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveTree(bg, "/data/other"); err != nil {
		t.Fatal(err)
	}
	if srv.FS.Exists("/data/Media/TV/Show") || srv.FS.Exists("/data/other") || !srv.FS.Exists("/data/Media/TV/Show2") {
		t.Error("wrong things removed")
	}
	// The path rtorrent received is the cleaned one.
	var sent []any
	for _, call := range executeCalls(srv) {
		sent = append(sent, call.Args[len(call.Args)-1])
	}
	if sent[0] != "/data/Media/TV/Show" || sent[1] != "/data/Media/TV/Show2/e01.mkv" {
		t.Errorf("sent %v", sent)
	}
}

func TestCopyTreeReturnsBeforeTheCopyFinishes(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/src/a", 5)
	release := make(chan struct{})
	var started atomic.Bool
	srv.FS.SetCopyHook(func(src, dst string) error {
		started.Store(true)
		<-release
		return nil
	})
	if err := c.CopyTree(bg, "/data/src", "/data/dst", "/data/.m/ok"); err != nil {
		t.Fatal(err)
	}
	if srv.FS.Exists("/data/dst") {
		t.Fatal("the copy finished before the hook was released: CopyTree waited")
	}
	close(release)
	srv.FS.WaitCopies()
	if !started.Load() || !srv.FS.Exists("/data/dst/a") {
		t.Error("copy did not happen")
	}
	calls := executeCalls(srv)
	last := calls[len(calls)-1]
	// One constant script, every path its own argument; the marker is written
	// by the script only if cp succeeded.
	want := []any{"", "sh", "-c", CopyScript, "agos", "/data/src", "/data/dst", "/data/.m/ok"}
	if last.Method != "execute.throw.bg" || !reflect.DeepEqual(last.Args, want) {
		t.Errorf("call = %#v, want args %#v", last, want)
	}
	if !srv.FS.Exists("/data/.m/ok") {
		t.Error("the success marker was not written after a successful copy")
	}
}

func TestCopyScriptHoldsNoPath(t *testing.T) {
	for _, bad := range []string{"/data", "src", "dst"} {
		if strings.Contains(CopyScript, bad) {
			t.Errorf("the script text contains %q", bad)
		}
	}
	if CopyScript != `cp -a -- "$1" "$2" && : > "$3"` {
		t.Errorf("script = %q", CopyScript)
	}
}

func TestCopyTreeLeavesNoMarkerWhenCpFails(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/src/a", 5)
	srv.FS.SetCopyExitsNonZero(true)
	if err := c.CopyTree(bg, "/data/src", "/data/dst", "/data/.m/ok"); err != nil {
		t.Fatal(err)
	}
	srv.FS.WaitCopies()
	if srv.FS.Exists("/data/.m/ok") {
		t.Error("a marker was written for a copy that did not end successfully")
	}
}

func TestCopyTreeRefusesAMarkerThatIsTheCopy(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/src/a", 5)
	for _, m := range []string{"/data/dst", "/data/src", "rel"} {
		if err := c.CopyTree(bg, "/data/src", "/data/dst", m); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("marker %q: %v", m, err)
		}
	}
}

func TestRenameAcrossABindMountOfTheSameDevice(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.Mount("/", 7)
	srv.FS.Mount("/bind", 7) // same device, its own findmnt target
	srv.FS.WriteFile("/a/x", 1)
	srv.FS.MkdirAll("/bind/dir")
	err := c.RenameNoClobber(bg, "/a/x", "/bind/dir/x")
	if !errors.Is(err, ErrCrossDevice) {
		t.Fatalf("err = %v, want ErrCrossDevice although the device ids are equal", err)
	}
	for _, call := range executeCalls(srv) {
		if len(call.Args) > 1 && call.Args[1] == "mv" {
			t.Error("mv was started across mount targets")
		}
	}
	if !srv.FS.Exists("/a/x") {
		t.Error("source touched")
	}
}

func TestMountTargetSendsFindmntWithThePathAsItsOwnArgument(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile(nasty+"/f", 1)
	if m, err := c.MountTarget(bg, nasty+"/f"); err != nil || m != "/" {
		t.Fatalf("%q %v", m, err)
	}
	calls := executeCalls(srv)
	want := []any{"", "findmnt", "-n", "-o", "TARGET", "-T", nasty + "/f"}
	if !reflect.DeepEqual(calls[len(calls)-1].Args, want) {
		t.Errorf("args = %#v", calls[len(calls)-1].Args)
	}
	srv.FS.SetFindmntMissing(true)
	if _, err := c.MountTarget(bg, "/"); !errors.Is(err, ErrCantTell) {
		t.Errorf("missing findmnt: %v", err)
	}
}

func TestCopyTreeFailureLeavesNothing(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/src/a", 5)
	srv.FS.SetCopyHook(func(src, dst string) error { return errors.New("disk full") })
	if err := c.CopyTree(bg, "/data/src", "/data/dst", "/data/.m/ok"); err != nil {
		t.Fatal("the failure is only visible later")
	}
	srv.FS.WaitCopies()
	if srv.FS.Exists("/data/dst") {
		t.Error("a failed copy left a destination")
	}
}

func TestCopyTreeRefusesAnExistingDestination(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/src/a", 5)
	srv.FS.MkdirAll("/data/dst")
	if err := c.CopyTree(bg, "/data/src", "/data/dst", "/data/.m/ok"); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v", err)
	}
	for _, call := range executeCalls(srv) {
		if call.Method == "execute.throw.bg" {
			t.Error("cp was started")
		}
	}
	if err := c.CopyTree(bg, "src", "/data/dst2", "/data/.m/ok"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("relative src: %v", err)
	}
}

func TestDiskUsage(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.Mount("/mnt/my disk", 3)
	srv.FS.SetDisk("/mnt/my disk", 1000000, 250000)
	srv.FS.WriteFile("/mnt/my disk/x", 1)
	total, free, err := c.DiskUsage(bg, "/mnt/my disk/x")
	if err != nil {
		t.Fatal(err)
	}
	if total != 1000000*1024 || free != 250000*1024 {
		t.Errorf("total=%d free=%d", total, free)
	}
	if _, _, err := c.DiskUsage(bg, "/mnt/none"); err == nil {
		t.Error("missing path accepted")
	}
}

func TestParseDF(t *testing.T) {
	good := map[string]struct{ total, free int64 }{
		"Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 1000 600 400 60% /\n":        {1000 * 1024, 400 * 1024},
		"Filesystem 1024-blocks Used Available Capacity Mounted on\nmy fs 1000 600 400 60% /mnt/my disk\n": {1000 * 1024, 400 * 1024},
		"Filesystem 1024-blocks Used Available Capacity Mounted on\n//u@h/Share 5 3 2 60% /mnt/a 50% b\n":  {5 * 1024, 2 * 1024},
	}
	for in, w := range good {
		total, free, err := parseDF(in)
		if err != nil || total != w.total || free != w.free {
			t.Errorf("parseDF(%q) = %d, %d, %v", in, total, free, err)
		}
	}
	for _, bad := range []string{"", "Filesystem\n", "Filesystem\n/dev/x a b c d% /\n"} {
		if _, _, err := parseDF(bad); err == nil {
			t.Errorf("parseDF(%q) accepted", bad)
		}
	}
}

func TestExistsOnMissingPathIsFalseNilViaCaptureNothrow(t *testing.T) {
	c, srv := newClient(t)
	ok, err := c.Exists(bg, "/data/none")
	if ok || err != nil {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
	if got := executeCalls(srv); len(got) != 1 || got[0].Method != "execute.capture_nothrow" {
		t.Errorf("calls = %#v", got)
	}
}

func TestProtectedReturnsACleanedCopy(t *testing.T) {
	c, _ := newClient(t)
	c.Protect("/srv/keep/", "/data/./Media")
	got := c.Protected()
	if len(got) != 2 || got[0] != "/srv/keep" || got[1] != "/data/Media" {
		t.Errorf("Protected = %v", got)
	}
	got[0] = "/changed"
	if c.Protected()[0] != "/srv/keep" {
		t.Error("Protected returns the client's own slice")
	}
}

func TestRenameNoClobberUsesNoTargetDirectory(t *testing.T) {
	// -T stops mv from moving INTO a destination that is a directory.
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/a", 1)
	c.RenameNoClobber(bg, "/data/a", "/data/b")
	var got []any
	for _, call := range executeCalls(srv) {
		if call.Args[1] == "mv" {
			got = call.Args
		}
	}
	want := []any{"", "mv", "-nT", "--", "/data/a", "/data/b"}
	if !slices.Equal(got, want) {
		t.Errorf("mv call = %#v, want %#v", got, want)
	}
}

func TestExistsAcceptsOutputWithOrWithoutANewline(t *testing.T) {
	for _, out := range []string{"/data/a\n", "/data/a"} {
		if there, err := existsFromStat(out, "/data/a"); err != nil || !there {
			t.Errorf("%q: %v, %v", out, there, err)
		}
	}
	if there, err := existsFromStat("", "/data/a"); err != nil || there {
		t.Errorf("empty: %v, %v", there, err)
	}
	if _, err := existsFromStat("/other\n", "/data/a"); err == nil {
		t.Error("another path's name was accepted")
	}
}

func TestRenameNoClobberNoticesADestinationThatAppearsDuringTheMove(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/a", 1)
	srv.FS.SetMvHook(func(fs *fake.FS, src, dst string) bool {
		fs.WriteFile(dst, 9) // someone else got there first; mv -n then skips
		return false
	})
	err := c.RenameNoClobber(bg, "/data/a", "/data/b")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	if !srv.FS.Exists("/data/a") {
		t.Error("source was lost")
	}
	if n, _ := srv.FS.Size("/data/b"); n != 9 {
		t.Error("the other file was overwritten")
	}
}

func TestRenameNoClobberNoticesADestinationThatNeverAppears(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/a", 1)
	srv.FS.SetMvHook(func(fs *fake.FS, src, dst string) bool {
		fs.Remove(src) // mv "succeeds" but nothing arrives
		return true
	})
	err := c.RenameNoClobber(bg, "/data/a", "/data/b")
	if err == nil || errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want a did-not-appear error", err)
	}
}

func TestTreeStatsCountsFilesAndBytes(t *testing.T) {
	c, srv := newClient(t)
	srv.FS.WriteFile("/data/Show/a.mkv", 100)
	srv.FS.WriteFile("/data/Show/sub/b.srt", 5)
	srv.FS.WriteFile("/data/Single.mkv", 7)
	n, b, err := c.TreeStats(bg, "/data/Show")
	if err != nil || n != 2 || b != 105 {
		t.Errorf("tree = %d files, %d bytes, %v", n, b, err)
	}
	n, b, err = c.TreeStats(bg, "/data/Single.mkv")
	if err != nil || n != 1 || b != 7 {
		t.Errorf("file = %d files, %d bytes, %v", n, b, err)
	}
	if _, _, err := c.TreeStats(bg, "/data/none"); err == nil {
		t.Error("a missing path was accepted")
	}
	if _, _, err := c.TreeStats(bg, "relative"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("relative: %v", err)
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
