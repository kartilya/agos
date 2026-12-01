package fake

import (
	"reflect"
	"testing"
)

func TestFSBasics(t *testing.T) {
	fs := NewFS()
	fs.Mount("/data", 1)
	fs.Mount("/data/Media/Movies", 2)
	fs.MkdirAll("/data/Media/TV/Show")
	if err := fs.WriteFile("/data/Media/TV/Show/a.mkv", 100); err != nil {
		t.Fatal(err)
	}
	if !fs.Exists("/data/Media/TV/Show/a.mkv") || fs.IsDir("/data/Media/TV/Show/a.mkv") || !fs.IsDir("/data/Media/TV") {
		t.Error("exists / isdir wrong")
	}
	if n, ok := fs.Size("/data/Media/TV/Show/a.mkv"); !ok || n != 100 {
		t.Errorf("size = %d %v", n, ok)
	}
	if got := fs.List("/data/Media/TV/Show"); !reflect.DeepEqual(got, []string{"a.mkv"}) {
		t.Errorf("list = %v", got)
	}
	if fs.Dev("/data/Media/TV/Show") != 1 || fs.Dev("/data/Media/Movies/x") != 2 {
		t.Error("device lookup wrong")
	}

	if err := fs.Rename("/data/Media/TV/Show", "/data/Media/TV/Show2"); err != nil {
		t.Fatal(err)
	}
	if fs.Exists("/data/Media/TV/Show") || !fs.Exists("/data/Media/TV/Show2/a.mkv") {
		t.Error("rename did not move the subtree")
	}
	fs.MkdirAll("/data/Media/TV/Other")
	if err := fs.Rename("/data/Media/TV/Other", "/data/Media/TV/Show2"); err == nil {
		t.Error("rename over an existing path succeeded")
	}
	if err := fs.Rename("/nope", "/x"); err == nil {
		t.Error("rename of a missing path succeeded")
	}
	if err := fs.Remove("/data/Media/TV/Show2"); err != nil {
		t.Fatal(err)
	}
	if fs.Exists("/data/Media/TV/Show2/a.mkv") || fs.Exists("/data/Media/TV/Show2") {
		t.Error("remove left entries")
	}
	if err := fs.Remove("/data/Media/TV/Show2"); err == nil {
		t.Error("remove of a missing path succeeded")
	}
	if err := fs.WriteFile("/data/Media/TV/Other", 1); err == nil {
		t.Error("write over a directory succeeded")
	}
}

func TestFSRenameRefusesTheRoot(t *testing.T) {
	fs := NewFS()
	fs.MkdirAll("/x")
	if err := fs.Rename("/", "/x/y"); err == nil {
		t.Error("moved the root")
	}
	if !fs.IsDir("/") || !fs.IsDir("/x") {
		t.Error("tree damaged")
	}
}

func TestFSCopy(t *testing.T) {
	fs := NewFS()
	fs.WriteFile("/a/b/f", 7)
	if err := fs.Copy("/a", "/c"); err != nil {
		t.Fatal(err)
	}
	if n, ok := fs.Size("/c/b/f"); !ok || n != 7 || !fs.Exists("/a/b/f") {
		t.Error("copy wrong")
	}
	if fs.Copy("/a", "/c") == nil || fs.Copy("/nope", "/d") == nil || fs.Copy("/a", "/x/y/z") == nil || fs.Copy("/a", "/a/sub") == nil {
		t.Error("copy should refuse an existing destination, missing source or parent, or itself")
	}
}
