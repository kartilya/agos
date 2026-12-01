//go:build contract

package contract

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/rt"
)

// nasty is the awkward name from the client's own tests (spaces, quotes, $,
// backticks and a newline), plus a leading dash and a non-ASCII name.
const nasty = "a \"b\" $(c) `d` 'e'\nf"

var awkwardNames = []string{nasty, "-rf", "--version", "café ☕ ünï", "plain name", "$HOME", "*", "a;b|c&d"}

func TestShellHelpers(t *testing.T) {
	b, ctx := theBox, context.Background()
	c := b.c
	base := fmt.Sprintf("/data/sh%d", b.unique())
	t.Cleanup(func() { b.exec(nil, false, "rm", "-rf", "--", base) })

	t.Run("MkdirAll and Exists", func(t *testing.T) {
		deep := base + "/x y/z"
		if err := c.MkdirAll(ctx, deep); err != nil {
			t.Fatal(err)
		}
		if got := b.sh(t, `test -d "$1" && echo yes`, deep); got != "yes\n" {
			t.Fatalf("the folder was not made: %q", got)
		}
		for p, want := range map[string]bool{deep: true, base + "/nope": false, base + "/x y": true} {
			got, err := c.Exists(ctx, p)
			if err != nil || got != want {
				t.Errorf("Exists(%q) = %v, %v; want %v", p, got, err, want)
			}
		}
		// What execute.capture_nothrow really prints, for the record.
		raw := b.str(t, "execute.capture_nothrow", "", "stat", "-c", "%n", "--", deep)
		t.Logf("execute.capture_nothrow stat %%n -> %q", raw)
		if raw != deep && raw != deep+"\n" {
			t.Errorf("stat printed %q", raw)
		}
		raw = b.str(t, "execute.capture_nothrow", "", "stat", "-c", "%n", "--", base+"/nope")
		if raw != "" {
			t.Errorf("a missing path printed %q, want nothing", raw)
		}
		// A missing path is not an error for execute.capture_nothrow, but a
		// failing command is one for execute.capture.
		if _, err := b.callErr("execute.capture", "", "stat", "-c", "%d", "--", base+"/nope"); err == nil {
			t.Error("execute.capture of a failing stat did not fault")
		}
	})

	t.Run("Device and MountTarget", func(t *testing.T) {
		want := strings.TrimSpace(b.sh(t, `stat -c %d -- "$1"`, base))
		got, err := c.Device(ctx, base)
		if err != nil || got != want {
			t.Errorf("Device = %q, %v; want %q", got, err, want)
		}
		if b.sh(t, `command -v findmnt >/dev/null && echo yes`) != "yes\n" {
			t.Fatal("findmnt is not in the image")
		}
		mt, err := c.MountTarget(ctx, base)
		t.Logf("MountTarget(%s) = %q, %v (findmnt itself: %q)", base, mt, err, b.sh(t, `findmnt -n -o TARGET -T "$1"`, base))
		if err != nil || mt != strings.TrimSpace(b.sh(t, `findmnt -n -o TARGET -T "$1"`, base)) {
			t.Errorf("MountTarget(%s) = %q, %v", base, mt, err)
		}
		d2, err := c.Device(ctx, "/scratch2")
		if err != nil || d2 == got {
			t.Errorf("the tmpfs shares device %q with %s (%v)", d2, base, err)
		}
		if mt2, err := c.MountTarget(ctx, "/scratch2"); err != nil || mt2 != "/scratch2" {
			t.Errorf("MountTarget(/scratch2) = %q, %v", mt2, err)
		}
		same, err := c.SameFilesystem(ctx, base, "/scratch2")
		if err != nil || same {
			t.Errorf("SameFilesystem(base, tmpfs) = %v, %v", same, err)
		}
		if _, err := c.Device(ctx, base+"/nope"); !errors.Is(err, rt.ErrNotExist) {
			// the real error for a failed stat is a fault from execute.capture
			t.Logf("Device of a missing path: %v", err)
			if err == nil {
				t.Error("Device of a missing path succeeded")
			}
		}
	})

	t.Run("MountTarget of a bind mount", func(t *testing.T) {
		// /data and /bind-b are one volume mounted twice (see startBox), so
		// these two folders are one disk behind two mount targets. Nothing is
		// mounted here: the layout is made when the container starts.
		src, mnt := "/data/shell-bindsrc", "/bind-b/shell-bindmnt"
		b.sh(t, `mkdir -p "$1" "$2"`, src, mnt)
		t.Cleanup(func() { b.sh(t, `rm -rf "$1" "$2"`, src, mnt) })
		dsrc, _ := c.Device(ctx, src)
		dmnt, _ := c.Device(ctx, mnt)
		if dsrc == "" || dsrc != dmnt {
			t.Fatalf("%s and %s are on devices %q and %q: not one disk", src, mnt, dsrc, dmnt)
		}
		msrc, err1 := c.MountTarget(ctx, src)
		mmnt, err2 := c.MountTarget(ctx, mnt)
		t.Logf("device %s vs %s; findmnt target %q vs %q", dsrc, dmnt, msrc, mmnt)
		if err1 != nil || err2 != nil || msrc == mmnt {
			t.Errorf("a bind mount shares its folder's findmnt target: %q (%v) vs %q (%v)", msrc, err1, mmnt, err2)
		}
		same, err := c.SameFilesystem(ctx, src, mnt)
		t.Logf("devices equal: %v; SameFilesystem = %v, %v", dsrc == dmnt, same, err)
		if err != nil || same {
			t.Errorf("SameFilesystem across a bind mount = %v, %v; want false", same, err)
		}
		// A rename into the bind mount is refused rather than copied.
		b.put(t, src+"/f", []byte("x"))
		if err := c.RenameNoClobber(ctx, src+"/f", mnt+"/f"); !errors.Is(err, rt.ErrCrossDevice) {
			t.Errorf("RenameNoClobber across a bind mount = %v; want ErrCrossDevice", err)
		}
	})

	t.Run("RenameNoClobber with awkward names", func(t *testing.T) {
		dir := base + "/rn"
		b.sh(t, `mkdir -p "$1"`, dir)
		for i, name := range awkwardNames {
			src, dst := dir+"/"+name, dir+"/renamed "+strconv.Itoa(i)+" "+name
			if strings.Contains(name, "/") {
				continue
			}
			b.put(t, src, []byte("data "+strconv.Itoa(i)))
			if err := c.RenameNoClobber(ctx, src, dst); err != nil {
				t.Errorf("%q: %v", name, err)
				continue
			}
			if got := b.sh(t, `cat -- "$1"`, dst); got != "data "+strconv.Itoa(i) {
				t.Errorf("%q: the content is %q", name, got)
			}
			if there, _ := c.Exists(ctx, src); there {
				t.Errorf("%q: the source is still there", name)
			}
			// The target exists now: refuse, and change nothing.
			b.put(t, src, []byte("again"))
			if err := c.RenameNoClobber(ctx, src, dst); !errors.Is(err, rt.ErrExists) {
				t.Errorf("%q: a rename onto an existing file gave %v; want ErrExists", name, err)
			}
			if got := b.sh(t, `cat -- "$1"`, dst); got != "data "+strconv.Itoa(i) {
				t.Errorf("%q: the target was changed to %q", name, got)
			}
		}
		// Onto an existing folder: mv -T must not move into it.
		b.sh(t, `mkdir -p "$1/srcdir" "$1/dstdir" && : > "$1/srcdir/a"`, dir)
		if err := c.RenameNoClobber(ctx, dir+"/srcdir", dir+"/dstdir"); !errors.Is(err, rt.ErrExists) {
			t.Errorf("a rename onto an existing folder gave %v; want ErrExists", err)
		}
		if got := b.sh(t, `ls -A "$1/dstdir" | wc -l`, dir); strings.TrimSpace(got) != "0" {
			t.Errorf("the folder target was moved into: %q", got)
		}
		// The race the helper guards against: mv -n skips silently when the
		// target is there, with exit status 0.
		out, err := b.callErr("execute.throw", "", "mv", "-nT", "--", dir+"/srcdir", dir+"/dstdir")
		t.Logf("mv -nT onto an existing folder through execute.throw: %v, %v", out, err)
		if err != nil {
			t.Logf("(so the helper's after-check is not what catches it on this version)")
		}
		if there, _ := c.Exists(ctx, dir+"/srcdir"); !there {
			t.Error("mv -nT onto an existing folder moved the source")
		}
		// Across disks: refused before mv runs.
		b.put(t, dir+"/cross", []byte("x"))
		if err := c.RenameNoClobber(ctx, dir+"/cross", "/scratch2/cross"); !errors.Is(err, rt.ErrCrossDevice) {
			t.Errorf("a rename to another disk gave %v; want ErrCrossDevice", err)
		}
	})

	t.Run("TreeStats", func(t *testing.T) {
		tree := base + "/ts"
		b.put(t, tree+"/a", make([]byte, 1000))
		b.put(t, tree+"/d/e f", make([]byte, 2500))
		b.sh(t, `ln -s a "$1/link"; mkdir "$1/empty"`, tree)
		files, bytes, err := c.TreeStats(ctx, tree)
		if err != nil || files != 2 || bytes != 3500 {
			t.Errorf("TreeStats = %d, %d, %v; want 2, 3500", files, bytes, err)
		}
		files, bytes, err = c.TreeStats(ctx, tree+"/a")
		if err != nil || files != 1 || bytes != 1000 {
			t.Errorf("TreeStats of a file = %d, %d, %v", files, bytes, err)
		}
		if _, _, err := c.TreeStats(ctx, tree+"/missing"); err == nil {
			t.Error("TreeStats of a missing path did not fail")
		}
	})

	t.Run("CopyTree", func(t *testing.T) {
		src, dst, marker := base+"/cp src", base+"/cp dst", base+"/cp marker"
		b.put(t, src+"/one", randBytes(1, 1<<20))
		b.put(t, src+"/sub dir/two", randBytes(2, 1<<20))
		start := time.Now()
		if err := c.CopyTree(ctx, src, dst, marker); err != nil {
			t.Fatal(err)
		}
		t.Logf("CopyTree returned after %v", time.Since(start))
		waitUntil(t, "the copy marker", func() bool { ok, _ := c.Exists(ctx, marker); return ok })
		if got := b.sh(t, `diff -r -- "$1" "$2" && echo same`, src, dst); got != "same\n" {
			t.Errorf("the copy differs: %q", got)
		}
		if err := c.CopyTree(ctx, src, dst, marker+"2"); !errors.Is(err, rt.ErrExists) {
			t.Errorf("a copy onto an existing path gave %v; want ErrExists", err)
		}
		// A copy that fails leaves no marker.
		if err := c.CopyTree(ctx, base+"/does not exist", base+"/cp dst2", base+"/cp marker2"); err != nil {
			t.Fatalf("starting a failing copy: %v", err)
		}
		time.Sleep(1500 * time.Millisecond)
		if ok, _ := c.Exists(ctx, base+"/cp marker2"); ok {
			t.Error("a failed copy left a marker")
		}
		if ok, _ := c.Exists(ctx, base+"/cp dst2"); ok {
			t.Error("a failed copy left a destination")
		}
	})

	t.Run("RemoveTree", func(t *testing.T) {
		tree := base + "/rm me"
		b.put(t, tree+"/a b/c", []byte("x"))
		if err := c.RemoveTree(ctx, tree); err != nil {
			t.Fatal(err)
		}
		if ok, _ := c.Exists(ctx, tree); ok {
			t.Error("the tree is still there")
		}
		if err := c.RemoveTree(ctx, tree); err != nil {
			t.Errorf("removing a missing tree: %v", err)
		}
	})

	t.Run("DiskUsage", func(t *testing.T) {
		for _, p := range []string{base, "/scratch2"} {
			total, free, err := c.DiskUsage(ctx, p)
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			t.Logf("DiskUsage(%s) = %d total, %d free; df says %q", p, total, free, strings.ReplaceAll(b.sh(t, `df -Pk -- "$1" | tail -1`, p), "\n", ""))
			if total < 1<<20 || free < 0 || free > total {
				t.Errorf("DiskUsage(%s) = %d, %d is not plausible", p, total, free)
			}
		}
		// A folder with a space in its name, on a mount whose name has one too.
		b.sh(t, `mkdir -p "$1/sp ace"`, base)
		if total, _, err := c.DiskUsage(ctx, base+"/sp ace"); err != nil || total == 0 {
			t.Errorf("DiskUsage of a path with a space: %d, %v", total, err)
		}
	})
}

// waitUntil polls cond for up to 30 s.
func waitUntil(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
