package fake

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
)

// FS is an in-memory file tree with a device id per mount point. Paths are
// the server's: absolute, forward slashes. It is safe for concurrent use.
type FS struct {
	mu        sync.Mutex
	nodes     map[string]node
	mounts    map[string]int
	disks     map[string][2]int64 // mount point -> total, free KiB
	hook      func(src, dst string) error
	after     func(fs *FS, src, dst string)
	mvHook    func(fs *FS, src, dst string) bool
	copyFails bool
	noFindmnt bool
	copies    sync.WaitGroup
}

type node struct {
	dir  bool
	size int64
}

// NewFS returns a tree holding only "/", on device 0.
func NewFS() *FS {
	return &FS{
		nodes:  map[string]node{"/": {dir: true}},
		mounts: map[string]int{"/": 0},
	}
}

func clean(p string) string { return path.Clean("/" + p) }

// Mount puts dir (made if absent) on device dev. Everything under it, down to
// a deeper mount, is on that device.
func (f *FS) Mount(dir string, dev int) {
	dir = clean(dir)
	f.MkdirAll(dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mounts[dir] = dev
}

// Dev is the device id of the mount point holding p.
func (f *FS) Dev(p string) int {
	p = clean(p)
	f.mu.Lock()
	defer f.mu.Unlock()
	best, dev := "", 0
	for m, d := range f.mounts {
		if (p == m || m == "/" || strings.HasPrefix(p, m+"/")) && len(m) >= len(best) {
			best, dev = m, d
		}
	}
	return dev
}

// MountPoint is the mount target holding p, as `findmnt -T` prints it. Two
// mount targets may share a device (a bind mount, even of a directory inside
// the filesystem of its parent): a rename between them fails with EXDEV
// although `stat -c %d` is equal.
func (f *FS) MountPoint(p string) string {
	p = clean(p)
	f.mu.Lock()
	defer f.mu.Unlock()
	best := "/"
	for m := range f.mounts {
		if (p == m || strings.HasPrefix(p, m+"/")) && len(m) > len(best) {
			best = m
		}
	}
	return best
}

// MkdirAll makes dir and any missing parents. A file in the way is an error.
func (f *FS) MkdirAll(dir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mkdirAll(clean(dir))
}

func (f *FS) mkdirAll(dir string) error {
	var missing []string
	for p := dir; ; p = path.Dir(p) {
		if n, ok := f.nodes[p]; ok {
			if !n.dir {
				return fmt.Errorf("%s: not a directory", p)
			}
			break
		}
		missing = append(missing, p)
	}
	for _, p := range missing {
		f.nodes[p] = node{dir: true}
	}
	return nil
}

// WriteFile creates or replaces a file of the given size, making parents.
func (f *FS) WriteFile(p string, size int64) error {
	p = clean(p)
	f.mu.Lock()
	defer f.mu.Unlock()
	if n, ok := f.nodes[p]; ok && n.dir {
		return fmt.Errorf("%s: is a directory", p)
	}
	if err := f.mkdirAll(path.Dir(p)); err != nil {
		return err
	}
	f.nodes[p] = node{size: size}
	return nil
}

// Exists reports whether p is a file or directory.
func (f *FS) Exists(p string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.nodes[clean(p)]
	return ok
}

// IsDir reports whether p is a directory.
func (f *FS) IsDir(p string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.nodes[clean(p)]
	return ok && n.dir
}

// Size is a file's size; ok is false if p is missing or a directory.
func (f *FS) Size(p string) (size int64, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.nodes[clean(p)]
	if !ok || n.dir {
		return 0, false
	}
	return n.size, true
}

// List returns the sorted names directly inside dir, or nil if dir is not a
// directory.
func (f *FS) List(dir string) []string {
	dir = clean(dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	if n, ok := f.nodes[dir]; !ok || !n.dir {
		return nil
	}
	prefix := dir
	if dir != "/" {
		prefix += "/"
	}
	var names []string
	for p := range f.nodes {
		if p != "/" && path.Dir(p) == dir {
			names = append(names, strings.TrimPrefix(p, prefix))
		}
	}
	sort.Strings(names)
	return names
}

// Rename moves a file or directory tree. It never overwrites: an existing
// destination is an error, and so is a missing source or destination parent.
// It does not model device boundaries; callers compare Dev themselves.
func (f *FS) Rename(from, to string) error {
	from, to = clean(from), clean(to)
	if from == "/" {
		return fmt.Errorf("cannot move /")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.nodes[from]; !ok {
		return fmt.Errorf("%s: no such file or directory", from)
	}
	if _, ok := f.nodes[to]; ok {
		return fmt.Errorf("%s: file exists", to)
	}
	if n, ok := f.nodes[path.Dir(to)]; !ok || !n.dir {
		return fmt.Errorf("%s: no such directory", path.Dir(to))
	}
	if strings.HasPrefix(to, from+"/") {
		return fmt.Errorf("cannot move %s into itself", from)
	}
	moved := map[string]node{}
	for p, n := range f.nodes {
		if p == from || strings.HasPrefix(p, from+"/") {
			moved[to+strings.TrimPrefix(p, from)] = n
			delete(f.nodes, p)
		}
	}
	for p, n := range moved {
		f.nodes[p] = n
	}
	return nil
}

// Remove deletes a file, or a directory with everything under it.
func (f *FS) Remove(p string) error {
	p = clean(p)
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.nodes[p]; !ok || p == "/" {
		return fmt.Errorf("%s: cannot remove", p)
	}
	for q := range f.nodes {
		if q == p || strings.HasPrefix(q, p+"/") {
			delete(f.nodes, q)
		}
	}
	return nil
}

// SetDisk sets the size and free space, in KiB, that df reports for the
// mount point mount.
func (f *FS) SetDisk(mount string, totalKB, freeKB int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.disks == nil {
		f.disks = map[string][2]int64{}
	}
	f.disks[clean(mount)] = [2]int64{totalKB, freeKB}
}

// df answers `df -Pk -- p` for the mount point holding p.
func (f *FS) df(p string) (string, error) {
	p = clean(p)
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.nodes[p]; !ok {
		return "", fmt.Errorf("df: %s: No such file or directory", p)
	}
	best := "/"
	for m := range f.mounts {
		if (p == m || strings.HasPrefix(p, m+"/")) && len(m) > len(best) {
			best = m
		}
	}
	d := f.disks[best]
	pct := 0
	if d[0] > 0 {
		pct = int((d[0] - d[1]) * 100 / d[0])
	}
	return fmt.Sprintf("Filesystem     1024-blocks      Used Available Capacity Mounted on\n"+
		"fake%d %d %d %d %d%% %s\n", f.mounts[best], d[0], d[0]-d[1], d[1], pct, best), nil
}

// Copy copies a file or directory tree. It never overwrites: a missing
// source, an existing destination or a missing destination parent is an
// error.
func (f *FS) Copy(from, to string) error {
	from, to = clean(from), clean(to)
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.nodes[from]; !ok {
		return fmt.Errorf("%s: no such file or directory", from)
	}
	if _, ok := f.nodes[to]; ok {
		return fmt.Errorf("%s: file exists", to)
	}
	if n, ok := f.nodes[path.Dir(to)]; !ok || !n.dir {
		return fmt.Errorf("%s: no such directory", path.Dir(to))
	}
	if to == from || strings.HasPrefix(to, from+"/") {
		return fmt.Errorf("cannot copy %s into itself", from)
	}
	copied := map[string]node{}
	for p, n := range f.nodes {
		if p == from || strings.HasPrefix(p, from+"/") {
			copied[to+strings.TrimPrefix(p, from)] = n
		}
	}
	for p, n := range copied {
		f.nodes[p] = n
	}
	return nil
}

// SetCopyHook installs fn, which runs on the copy's own goroutine before a
// background copy (execute.throw.bg cp) touches the tree. It may block to
// delay the copy; a non-nil return makes the copy fail, leaving nothing at
// the destination. nil removes the hook.
func (f *FS) SetCopyHook(fn func(src, dst string) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hook = fn
}

// SetCopyAfter installs fn, which runs on the copy's goroutine once a
// background copy has succeeded, so a test can make the copy come out wrong
// (a truncated file, a missing one). nil removes it.
func (f *FS) SetCopyAfter(fn func(fs *FS, src, dst string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.after = fn
}

// SetCopyExitsNonZero makes every background copy build the whole tree and
// then exit non-zero, as cp does when its last step (a chmod, an xattr)
// fails: the data is all there, but the copy did not end successfully, so no
// success marker is written.
func (f *FS) SetCopyExitsNonZero(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.copyFails = on
}

// SetFindmntMissing makes findmnt fail as it does where it is not installed.
func (f *FS) SetFindmntMissing(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noFindmnt = on
}

// FindmntMissing reports whether findmnt is made to fail.
func (f *FS) FindmntMissing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.noFindmnt
}

// SetMvHook installs fn, which runs just before `mv -nT` acts. It may change
// the tree (create the destination, remove the source). If it returns true mv
// does nothing and exits 0, as one that skipped its work would. nil removes it.
func (f *FS) SetMvHook(fn func(fs *FS, src, dst string) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mvHook = fn
}

// FileSizes lists the size of every file at or under p, as find prints them.
func (f *FS) FileSizes(p string) (sizes []int64, ok bool) {
	p = clean(p)
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, found := f.nodes[p]; !found {
		return nil, false
	}
	keys := make([]string, 0)
	for q, n := range f.nodes {
		if !n.dir && (q == p || strings.HasPrefix(q, p+"/")) {
			keys = append(keys, q)
		}
	}
	sort.Strings(keys)
	for _, q := range keys {
		sizes = append(sizes, f.nodes[q].size)
	}
	return sizes, true
}

// WaitCopies blocks until every background copy started so far has finished.
func (f *FS) WaitCopies() { f.copies.Wait() }

// startCopy runs a background copy and returns at once, as rtorrent does.
func (f *FS) startCopy(src, dst, marker string) {
	f.mu.Lock()
	hook, after, fails := f.hook, f.after, f.copyFails
	f.mu.Unlock()
	f.copies.Add(1)
	go func() {
		defer f.copies.Done()
		if hook != nil && hook(src, dst) != nil {
			return
		}
		if f.Copy(src, dst) != nil {
			return
		}
		if marker != "" && !fails {
			f.WriteFile(marker, 0)
		}
		if after != nil {
			after(f, src, dst)
		}
	}()
}
