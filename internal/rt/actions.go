package rt

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"getagos.app/agos/internal/xmlrpc"
)

var (
	// ErrExists means a destination is already there; nothing was changed.
	ErrExists = errors.New("rt: destination already exists")
	// ErrCrossDevice means a rename would have been a copy across disks.
	ErrCrossDevice = errors.New("rt: source and destination are on different devices")
	// ErrUnsafePath means a path was refused before anything was run.
	ErrUnsafePath = errors.New("rt: unsafe path")
	// ErrNotExist means a path is not there.
	ErrNotExist = errors.New("rt: path does not exist")
	// ErrSessionSave means rtorrent made a change but could not save its
	// session, so the change may be lost at the next restart.
	ErrSessionSave = errors.New("rt: changed, but saving the session failed")
	// ErrBadLabel means a label cannot go into a load command.
	ErrBadLabel = errors.New("rt: label cannot be used when adding a torrent")
)

// Start starts a torrent.
func (c *Client) Start(ctx context.Context, hash string) error {
	_, err := c.tr.Call(ctx, "d.start", hash)
	return err
}

// Stop stops a torrent and closes its files. If the stop fails the torrent is
// left as it was.
func (c *Client) Stop(ctx context.Context, hash string) error {
	if _, err := c.tr.Call(ctx, "d.stop", hash); err != nil {
		return err
	}
	_, err := c.tr.Call(ctx, "d.close", hash)
	return err
}

// Directory is the torrent's d.directory: the folder it is pointed at (for a
// multi-file torrent, its own folder). Unlike d.base_path it is known for a
// closed download too.
func (c *Client) Directory(ctx context.Context, hash string) (string, error) {
	res, err := c.tr.Call(ctx, "d.directory", hash)
	if err != nil {
		return "", err
	}
	s, ok := res.(string)
	if !ok {
		return "", fmt.Errorf("rt: d.directory returned %T", res)
	}
	return s, nil
}

// Recheck makes rtorrent hash-check a torrent's data.
func (c *Client) Recheck(ctx context.Context, hash string) error {
	_, err := c.tr.Call(ctx, "d.check_hash", hash)
	return err
}

// SetLabel sets a torrent's label. The label is a real parameter, so any text
// is allowed here, unlike LoadRaw and LoadMagnet.
func (c *Client) SetLabel(ctx context.Context, hash, label string) error {
	_, err := c.tr.Call(ctx, "d.custom1.set", hash, label)
	return err
}

// Erase removes a torrent from rtorrent. It never touches the data.
func (c *Client) Erase(ctx context.Context, hash string) error {
	_, err := c.tr.Call(ctx, "d.erase", hash)
	return err
}

// SetDirectory points a torrent at a directory and saves the session. If only
// the save fails the directory has changed; the error then wraps
// ErrSessionSave.
func (c *Client) SetDirectory(ctx context.Context, hash, dir string) error {
	if _, err := c.tr.Call(ctx, "d.directory.set", hash, dir); err != nil {
		return err
	}
	if _, err := c.tr.Call(ctx, "d.save_full_session", hash); err != nil {
		return fmt.Errorf("%w: %v", ErrSessionSave, err)
	}
	return nil
}

// checkLabel refuses a label that cannot go into a load command, which is a
// command string: d.custom1.set="<label>". The label is always quoted, because
// rtorrent splits an unquoted value at a space ("TV Shows" fails with "Junk at
// end of input") and at a comma, and drops leading blanks. Inside quotes the
// list and statement separators and braces and $ are literal on 0.15.5 and
// 0.16.28, but this still refuses them, along with quotes, the escape
// character and any control character: Settings uses the same rule for the
// mover's labels, and a smaller set is easier to keep correct.
func checkLabel(label string) error {
	for _, r := range label {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`,;"\{}$`, r) {
			return fmt.Errorf("%w: %q contains %q; add the torrent without it and use SetLabel",
				ErrBadLabel, label, r)
		}
	}
	return nil
}

// CheckLabel reports whether a label can go into a load command; see LoadRaw.
func CheckLabel(label string) error { return checkLabel(label) }

// loadExtras are the commands rtorrent runs on a torrent as it loads: the
// label (if any), the mark that Agos added it, and the add time.
func (c *Client) loadExtras(label string) ([]any, error) {
	if err := checkLabel(label); err != nil {
		return nil, err
	}
	var extras []any
	if label != "" {
		// Quoted, so a space or a leading blank belongs to the label. checkLabel
		// has refused the characters that would need escaping.
		extras = append(extras, `d.custom1.set="`+label+`"`)
	}
	return append(extras,
		"d.custom.set=agos,1",
		"d.custom.set=addtime,"+strconv.FormatInt(c.now().Unix(), 10)), nil
}

// LoadRaw adds a torrent from its file's bytes. The label goes into a command
// string, so one containing , ; " \ { } $ or a control character is refused
// with ErrBadLabel; add without it and call SetLabel.
func (c *Client) LoadRaw(ctx context.Context, data []byte, start bool, label string) error {
	if len(data) == 0 {
		return errors.New("rt: empty torrent file")
	}
	extras, err := c.loadExtras(label)
	if err != nil {
		return err
	}
	method := "load.raw"
	if start {
		method = "load.raw_start"
	}
	_, err = c.tr.Call(ctx, method, append([]any{"", data}, extras...)...)
	return err
}

// LoadMagnet adds a torrent from a magnet link or URL. Labels are limited as
// in LoadRaw.
func (c *Client) LoadMagnet(ctx context.Context, uri string, start bool, label string) error {
	if uri == "" {
		return errors.New("rt: empty uri")
	}
	extras, err := c.loadExtras(label)
	if err != nil {
		return err
	}
	method := "load.normal"
	if start {
		method = "load.start"
	}
	_, err = c.tr.Call(ctx, method, append([]any{"", uri}, extras...)...)
	return err
}

// IsNoSuchTorrent reports whether err is rtorrent's fault for a hash it does
// not know: "invalid parameters: info-hash not found" (fault -500) on 0.15.5
// and 0.16.28, "Could not find info-hash." (fault -501) on older versions.
func IsNoSuchTorrent(err error) bool {
	var f *xmlrpc.Fault
	if !errors.As(err, &f) {
		return false
	}
	m := strings.ToLower(f.Message)
	return strings.Contains(m, "could not find info-hash") || strings.Contains(m, "info-hash not found")
}

// Held says, without changing anything, whether rtorrent holds the torrent
// with this hash and whether it carries Agos's mark (agos = 1). A torrent that
// is there without the mark was not added by Agos.
func (c *Client) Held(ctx context.Context, hash string) (present, marked bool, err error) {
	res, err := c.tr.Call(ctx, "d.custom", hash, "agos")
	if err != nil {
		if IsNoSuchTorrent(err) {
			return false, false, nil
		}
		return false, false, err
	}
	mark, _ := res.(string)
	return true, mark == "1", nil
}

// ConfirmLoaded says whether rtorrent holds the torrent with this hash, and
// makes sure it carries the agos mark, the add time and the label. rtorrent
// answers a load with OK even when it dropped the torrent (0.15.5 does for a
// file with no tracker) or when an extra command failed (the torrent then has
// no mark and no label), so the answer to the load proves nothing. A torrent
// that is there without the mark or label gets them now, so call it only for a
// torrent this process loaded (see Held for the read-only look). A timeout is
// passed on so the caller can retry.
func (c *Client) ConfirmLoaded(ctx context.Context, hash, label string) (bool, error) {
	res, err := c.tr.Call(ctx, "d.custom", hash, "agos")
	if err != nil {
		if IsNoSuchTorrent(err) {
			return false, nil
		}
		return false, err
	}
	if mark, _ := res.(string); mark != "1" {
		if _, err := c.tr.Call(ctx, "d.custom.set", hash, "agos", "1"); err != nil {
			return true, err
		}
		if _, err := c.tr.Call(ctx, "d.custom.set", hash, "addtime", strconv.FormatInt(c.now().Unix(), 10)); err != nil {
			return true, err
		}
	}
	if label != "" {
		got, err := c.tr.Call(ctx, "d.custom1", hash)
		if err != nil {
			return true, err
		}
		if cur, _ := got.(string); cur != label {
			if err := c.SetLabel(ctx, hash, label); err != nil {
				return true, err
			}
		}
	}
	return true, nil
}

// XMLRPCLimit is rtorrent's limit on the size of one request, in bytes.
func (c *Client) XMLRPCLimit(ctx context.Context) (int64, error) {
	res, err := c.tr.Call(ctx, "network.xmlrpc.size_limit")
	if err != nil {
		return 0, err
	}
	n, ok := res.(int64)
	if !ok {
		return 0, fmt.Errorf("rt: network.xmlrpc.size_limit returned %T", res)
	}
	return n, nil
}

// SetXMLRPCLimit changes the request size limit.
func (c *Client) SetXMLRPCLimit(ctx context.Context, n int64) error {
	_, err := c.tr.Call(ctx, "network.xmlrpc.size_limit.set", "", n)
	return err
}

// DefaultDir is the directory rtorrent downloads into by default.
func (c *Client) DefaultDir(ctx context.Context) (string, error) {
	res, err := c.tr.Call(ctx, "directory.default")
	if err != nil {
		return "", err
	}
	s, ok := res.(string)
	if !ok {
		return "", fmt.Errorf("rt: directory.default returned %T", res)
	}
	return s, nil
}

// PID is rtorrent's process id. It changes when rtorrent restarts, which is
// when rtorrent forgets what was only set while it ran.
func (c *Client) PID(ctx context.Context) (int64, error) {
	res, err := c.tr.Call(ctx, "system.pid")
	if err != nil {
		return 0, err
	}
	n, ok := res.(int64)
	if !ok {
		return 0, fmt.Errorf("rt: system.pid returned %T", res)
	}
	return n, nil
}

// SpeedLimits are rtorrent's limits on everything it receives and sends, in
// bytes a second; 0 is no limit.
func (c *Client) SpeedLimits(ctx context.Context) (down, up int64, err error) {
	read := func(method string) int64 {
		if err != nil {
			return 0
		}
		var res any
		if res, err = c.tr.Call(ctx, method); err != nil {
			return 0
		}
		n, ok := res.(int64)
		if !ok {
			err = fmt.Errorf("rt: %s returned %T", method, res)
		}
		return n
	}
	down = read("throttle.global_down.max_rate")
	up = read("throttle.global_up.max_rate")
	return down, up, err
}

// SetSpeedLimits sets both limits, in KiB a second; 0 is no limit. rtorrent
// forgets them when it restarts, unless its config file sets them too.
func (c *Client) SetSpeedLimits(ctx context.Context, downKB, upKB int64) error {
	if _, err := c.tr.Call(ctx, "throttle.global_down.max_rate.set_kb", "", downKB); err != nil {
		return err
	}
	_, err := c.tr.Call(ctx, "throttle.global_up.max_rate.set_kb", "", upKB)
	return err
}

// CheckState is where a torrent's hash check stands.
type CheckState struct {
	// Queued: rtorrent means to check it (d.hashing is not 0).
	Queued bool
	// Running: the check is reading the data now.
	Running bool
	// Hashed is how many pieces the check has read so far.
	Hashed int64
	// Started: the torrent is meant to be running (d.state is 1).
	Started bool
}

func (c *Client) intOf(ctx context.Context, method, hash string) (int64, error) {
	res, err := c.tr.Call(ctx, method, hash)
	if err != nil {
		return 0, err
	}
	n, ok := res.(int64)
	if !ok {
		return 0, fmt.Errorf("rt: %s returned %T", method, res)
	}
	return n, nil
}

// CheckState reads where a torrent's hash check stands. It changes nothing.
func (c *Client) CheckState(ctx context.Context, hash string) (CheckState, error) {
	var s CheckState
	for _, f := range []struct {
		method string
		set    func(int64)
	}{
		{"d.hashing", func(n int64) { s.Queued = n != 0 }},
		{"d.is_hash_checking", func(n int64) { s.Running = n != 0 }},
		{"d.chunks_hashed", func(n int64) { s.Hashed = n }},
		{"d.state", func(n int64) { s.Started = n != 0 }},
	} {
		n, err := c.intOf(ctx, f.method, hash)
		if err != nil {
			return CheckState{}, err
		}
		f.set(n)
	}
	return s, nil
}

// RestartCheck takes a torrent's hash check out of rtorrent's queue and puts
// it back: stop, close, check again. The torrent is left stopped; start it
// once the check is done.
func (c *Client) RestartCheck(ctx context.Context, hash string) error {
	if err := c.Stop(ctx, hash); err != nil {
		return err
	}
	return c.Recheck(ctx, hash)
}
