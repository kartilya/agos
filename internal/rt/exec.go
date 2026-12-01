package rt

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"getagos.app/agos/internal/xmlrpc"
)

// These helpers are the only way Agos touches the server's disk. Each is one
// execute.* call whose program and every argument are separate parameters:
// nothing is ever put in a shell string. Paths are the server's (forward
// slashes) and must be absolute, so none can be read as an option; "--" goes
// before them anyway.

func (c *Client) throw(ctx context.Context, method string, argv ...string) error {
	args := []any{""}
	for _, a := range argv {
		args = append(args, a)
	}
	_, err := c.tr.Call(ctx, method, args...)
	return err
}

func (c *Client) capture(ctx context.Context, method string, argv ...string) (string, error) {
	args := []any{""}
	for _, a := range argv {
		args = append(args, a)
	}
	res, err := c.tr.Call(ctx, method, args...)
	if err != nil {
		return "", err
	}
	s, ok := res.(string)
	if !ok {
		return "", fmt.Errorf("rt: %s returned %T", method, res)
	}
	return s, nil
}

func absolute(p string) error {
	if !path.IsAbs(p) {
		return fmt.Errorf("%w: %q is not absolute", ErrUnsafePath, p)
	}
	return nil
}

// Exists reports whether a path exists. It runs stat through
// execute.capture_nothrow, which returns the output whatever the exit code:
// the name for a path that is there, nothing for one that is not. A missing
// path (empty output) is thus told apart from rtorrent failing (an error).
func (c *Client) Exists(ctx context.Context, p string) (bool, error) {
	if err := absolute(p); err != nil {
		return false, err
	}
	out, err := c.capture(ctx, "execute.capture_nothrow", "stat", "-c", "%n", "--", p)
	if err != nil {
		return false, err
	}
	return existsFromStat(out, p)
}

// existsFromStat reads what `stat -c %n` printed for p: nothing for a missing
// path, the name for one that is there (with or without the trailing newline,
// which rtorrent versions differ on).
func existsFromStat(out, p string) (bool, error) {
	switch out {
	case "":
		return false, nil
	case p, p + "\n":
		return true, nil
	}
	return false, fmt.Errorf("rt: stat printed %q for %q", out, p)
}

// Device is the id of the disk that holds a path.
func (c *Client) Device(ctx context.Context, p string) (string, error) {
	if err := absolute(p); err != nil {
		return "", err
	}
	out, err := c.capture(ctx, "execute.capture", "stat", "-c", "%d", "--", p)
	if err != nil {
		return "", err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return "", fmt.Errorf("%w: %s", ErrNotExist, p)
	}
	if _, err := strconv.ParseUint(out, 10, 64); err != nil {
		return "", fmt.Errorf("rt: stat printed %q for the device of %q", out, p)
	}
	return out, nil
}

// ErrCantTell means a question about the server's disk could not be answered
// (the tool is missing, failed or printed nothing). Callers treat it as "not
// the same filesystem".
var ErrCantTell = errors.New("rt: cannot tell")

// MountTarget is the mount target of the filesystem holding a path, from
// `findmnt -n -o TARGET -T <path>`. Unlike stat's %m it lists bind mounts of a
// directory that shares a disk with its parent. If findmnt is missing, fails
// or prints nothing the answer is ErrCantTell; a timeout is passed on.
func (c *Client) MountTarget(ctx context.Context, p string) (string, error) {
	if err := absolute(p); err != nil {
		return "", err
	}
	out, err := c.capture(ctx, "execute.capture", "findmnt", "-n", "-o", "TARGET", "-T", p)
	if err != nil {
		var f *xmlrpc.Fault
		if errors.As(err, &f) {
			return "", fmt.Errorf("%w: findmnt: %s", ErrCantTell, f.Message)
		}
		return "", err
	}
	out = strings.TrimSpace(out)
	if !path.IsAbs(out) || strings.Contains(out, "\n") {
		return "", fmt.Errorf("%w: findmnt printed %q for %q", ErrCantTell, out, p)
	}
	return out, nil
}

// SameFilesystem reports whether a rename between two folders is one
// rename(2): the same device and the same findmnt target. It answers false,
// with ErrCantTell, when it cannot tell. (The mover's job.sameFilesystem
// instead turns ErrCantTell into a plain "no": only a caller knows the safe
// answer, and for a move that is to copy.)
func (c *Client) SameFilesystem(ctx context.Context, a, b string) (bool, error) {
	da, err := c.Device(ctx, a)
	if err != nil {
		return false, err
	}
	db, err := c.Device(ctx, b)
	if err != nil {
		return false, err
	}
	if da != db {
		return false, nil
	}
	ma, err := c.MountTarget(ctx, a)
	if err != nil {
		return false, err
	}
	mb, err := c.MountTarget(ctx, b)
	if err != nil {
		return false, err
	}
	return ma == mb, nil
}

// MkdirAll makes a directory and any missing parents.
func (c *Client) MkdirAll(ctx context.Context, p string) error {
	if err := absolute(p); err != nil {
		return err
	}
	return c.throw(ctx, "execute.throw", "mkdir", "-p", "--", p)
}

// RenameNoClobber moves src to dst without overwriting anything. It refuses
// with ErrExists if dst is there and with ErrCrossDevice if the two parent
// directories are on different filesystems, by device or by mount point (mv would then copy, which can be slow
// and leaves a half-done move if it fails). It checks afterwards that src is
// gone and dst exists.
func (c *Client) RenameNoClobber(ctx context.Context, src, dst string) error {
	if err := absolute(src); err != nil {
		return err
	}
	if err := absolute(dst); err != nil {
		return err
	}
	// A guard behind the caller's own decision: refuse when the devices differ,
	// or when findmnt can see two different mount targets. If findmnt cannot
	// answer, only the device check is left (the mover has already sent
	// anything it can't vouch for down the copy path).
	same, err := c.SameFilesystem(ctx, path.Dir(src), path.Dir(dst))
	if errors.Is(err, ErrCantTell) {
		same, err = true, nil
	}
	if err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("%w: %s and %s", ErrCrossDevice, path.Dir(src), path.Dir(dst))
	}
	if there, err := c.Exists(ctx, dst); err != nil {
		return err
	} else if there {
		return fmt.Errorf("%w: %s", ErrExists, dst)
	}
	if err := c.throw(ctx, "execute.throw", "mv", "-nT", "--", src, dst); err != nil {
		return err
	}
	if left, err := c.Exists(ctx, src); err != nil {
		return err
	} else if left {
		// mv -n skips silently when dst appeared after the check above (-T
		// makes a directory there a name to refuse, not a place to move into).
		return fmt.Errorf("%w: %s (appeared during the move)", ErrExists, dst)
	}
	if there, err := c.Exists(ctx, dst); err != nil {
		return err
	} else if !there {
		return fmt.Errorf("rt: %s is gone but %s did not appear", src, dst)
	}
	return nil
}

// CopyScript is the whole text of the shell command CopyTree runs. It holds
// no path: src, dst and marker arrive as $1, $2 and $3, separate arguments,
// so nothing is ever put in a shell string. The marker is written only if cp
// exited 0.
const CopyScript = `cp -a -- "$1" "$2" && : > "$3"`

// CopyTree starts a background copy (cp -a) and returns as soon as rtorrent
// has accepted it; it does not wait. cp's exit status cannot be asked for, so
// the command writes the file marker only if cp succeeded: a marker that
// exists is the one fact that "the copy ended successfully". It refuses with
// ErrExists when dst is already there.
func (c *Client) CopyTree(ctx context.Context, src, dst, marker string) error {
	for _, p := range []string{src, dst, marker} {
		if err := absolute(p); err != nil {
			return err
		}
	}
	if path.Clean(marker) == path.Clean(dst) || path.Clean(marker) == path.Clean(src) {
		return fmt.Errorf("%w: the marker %q is the copy itself", ErrUnsafePath, marker)
	}
	if there, err := c.Exists(ctx, dst); err != nil {
		return err
	} else if there {
		return fmt.Errorf("%w: %s", ErrExists, dst)
	}
	return c.throw(ctx, "execute.throw.bg", "sh", "-c", CopyScript, "agos", src, dst, marker)
}

// TreeStats counts the files (not directories or links) under a path, or the
// path itself if it is a file, and adds up their sizes in bytes. It lists the
// sizes with find and stat, so directory entries, which differ between disks,
// never count. A path that is missing, or that find cannot read in full, is an
// error.
func (c *Client) TreeStats(ctx context.Context, p string) (files int, bytes int64, err error) {
	if err := absolute(p); err != nil {
		return 0, 0, err
	}
	out, err := c.capture(ctx, "execute.capture", "find", p, "-type", "f", "-exec", "stat", "-c", "%s", "{}", "+")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n, err := strconv.ParseInt(line, 10, 64)
		if err != nil || n < 0 {
			return 0, 0, fmt.Errorf("rt: stat printed %q for a size under %q", line, p)
		}
		files++
		bytes += n
	}
	return files, bytes, nil
}

// SharedFolder reports whether any torrent other than hash keeps files at,
// inside or around the path. A torrent whose data location cannot be worked
// out counts as sharing: the check fails closed. The test is on whole path components: /d/Show 2
// is not inside /d/Show. Removing data and moving data both refuse a folder
// another torrent depends on.
func SharedFolder(files, hash string, all []Torrent) bool {
	files = path.Clean(files)
	for _, o := range all {
		if o.Hash == hash {
			continue
		}
		p := o.DataPath()
		if p == "" {
			return true // can't see where it keeps its files: refuse rather than guess
		}
		if p == files || strings.HasPrefix(p, files+"/") || strings.HasPrefix(files, p+"/") {
			return true
		}
	}
	return false
}

// Protect adds paths that RemoveTree will never delete, nor any directory
// above them. It may be called more than once; the paths accumulate.
func (c *Client) Protect(paths ...string) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	for _, p := range paths {
		c.protected = append(c.protected, path.Clean("/"+p))
	}
}

// ProtectDefault protects rtorrent's default download folder and records that
// it is known (DefaultProtected).
func (c *Client) ProtectDefault(dir string) {
	c.Protect(dir)
	c.pmu.Lock()
	c.defaultKnown = true
	c.pmu.Unlock()
}

// DefaultProtected reports whether ProtectDefault has run. Until then a
// torrent saved in the default folder itself can't be told apart from one in
// a folder of its own, so nothing may be deleted.
func (c *Client) DefaultProtected() bool {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	return c.defaultKnown
}

// Protected returns the paths RemoveTree is told never to touch, cleaned.
func (c *Client) Protected() []string {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	return append([]string(nil), c.protected...)
}

// RemoveTree deletes a file or a directory tree. The path is cleaned first,
// then refused with ErrUnsafePath unless it is absolute, has at least two
// components, and is neither a protected path nor a parent of one.
func (c *Client) RemoveTree(ctx context.Context, p string) error {
	if err := absolute(p); err != nil {
		return err
	}
	p = path.Clean(p)
	if p == "/" || strings.Count(p, "/") < 2 {
		return fmt.Errorf("%w: %s is too close to the root", ErrUnsafePath, p)
	}
	c.pmu.Lock()
	protected := append([]string(nil), c.protected...)
	c.pmu.Unlock()
	for _, q := range protected {
		if p == q || strings.HasPrefix(q, p+"/") {
			return fmt.Errorf("%w: %s is, or holds, protected path %s", ErrUnsafePath, p, q)
		}
	}
	return c.throw(ctx, "execute.throw", "rm", "-rf", "--", p)
}

// df -Pk prints a header, then "filesystem 1024-blocks used available
// capacity mounted-on". The filesystem and the mount point may hold spaces,
// so anchor on the four numbers and the percent sign between them.
var dfLine = regexp.MustCompile(`(?s)^.+?\s+(\d+)\s+\d+\s+(\d+)\s+\d+%\s+/.*$`)

// DiskUsage reports the size and free space, in bytes, of the disk holding a
// path.
func (c *Client) DiskUsage(ctx context.Context, p string) (total, free int64, err error) {
	if err := absolute(p); err != nil {
		return 0, 0, err
	}
	out, err := c.capture(ctx, "execute.capture", "df", "-Pk", "--", p)
	if err != nil {
		return 0, 0, err
	}
	return parseDF(out)
}

func parseDF(out string) (total, free int64, err error) {
	_, body, ok := strings.Cut(out, "\n")
	if !ok {
		return 0, 0, fmt.Errorf("rt: df printed %q", out)
	}
	m := dfLine.FindStringSubmatch(strings.TrimRight(body, "\n"))
	if m == nil {
		return 0, 0, fmt.Errorf("rt: cannot read df line %q", body)
	}
	t, err1 := strconv.ParseInt(m[1], 10, 64)
	f, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("rt: cannot read df numbers in %q", body)
	}
	return t * 1024, f * 1024, nil
}
