package rt

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/xmlrpc"
)

// sentinel is an error with its own text that also matches one neutral error
// from the client package, so a caller outside rt needs only that one.
type sentinel struct {
	msg string
	is  error
}

func (e *sentinel) Error() string        { return e.msg }
func (e *sentinel) Is(target error) bool { return target == e.is }

var (
	// ErrExists means a destination is already there; nothing was changed.
	ErrExists = &sentinel{"rt: destination already exists", client.ErrExists}
	// ErrCrossDevice means a rename would have been a copy across disks.
	ErrCrossDevice = errors.New("rt: source and destination are on different devices")
	// ErrUnsafePath means a path was refused before anything was run.
	ErrUnsafePath = errors.New("rt: unsafe path")
	// ErrNotExist means a path is not there.
	ErrNotExist = errors.New("rt: path does not exist")
	// ErrSessionSave means rtorrent made a change but could not save its
	// session, so the change may be lost at the next restart.
	ErrSessionSave = &sentinel{"rt: changed, but saving the session failed", client.ErrSessionSave}
	// ErrBadLabel means a label cannot go into a load command.
	ErrBadLabel = &sentinel{"rt: label cannot be used when adding a torrent", client.ErrBadLabel}
)

// Start starts a torrent.
func (c *Client) Start(ctx context.Context, hash string) error {
	_, err := c.call(ctx, "d.start", hash)
	return err
}

// How long Stop waits for a tracker to answer, and how often it looks.
// rtorrent gives a tracker request two minutes before it fails it.
var (
	announceWait = 130 * time.Second
	announcePoll = 300 * time.Millisecond
)

// The values of t.latest_event that matter to Stop.
const (
	eventCompleted = 1
	eventStopped   = 3
)

// settleAnnounce waits while a tracker has not yet answered a "completed" or
// "stopped" announce.
//
// rtorrent 0.15 lets such a request finish by itself when the torrent is
// stopped, and gives the tracker a new request object that reports to nobody.
// Every later announce to that tracker then never ends: the torrent runs, the
// tracker shows it as not seeding, and only removing the torrent and adding it
// again helps. A download that has just finished is in exactly that state
// until the tracker answers, so stopping it has to wait for the answer.
//
// It is a best effort. If rtorrent can't be asked, or the tracker still hasn't
// answered when the wait is over, the stop goes ahead.
func (c *Client) settleAnnounce(ctx context.Context, hash string) {
	deadline := time.Now().Add(announceWait)
	for {
		rows, err := c.multicall(ctx, "t.multicall", hash, []string{"t.is_busy=", "t.latest_event="})
		if err != nil {
			return
		}
		pending := false
		for _, r := range rows {
			busy, event := r.flag(), r.int()
			if r.err != nil {
				return
			}
			if busy && (event == eventCompleted || event == eventStopped) {
				pending = true
			}
		}
		if !pending || !time.Now().Before(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(announcePoll):
		}
	}
}

// Stop stops a torrent and closes its files. If the stop fails the torrent is
// left as it was. It first lets a tracker answer the announce that says the
// download finished (see settleAnnounce).
func (c *Client) Stop(ctx context.Context, hash string) error {
	c.settleAnnounce(ctx, hash)
	return c.stopNow(ctx, hash)
}

// stopNow is Stop without the wait, for a torrent that is about to be removed:
// its trackers go with it.
func (c *Client) stopNow(ctx context.Context, hash string) error {
	if _, err := c.call(ctx, "d.stop", hash); err != nil {
		return err
	}
	_, err := c.call(ctx, "d.close", hash)
	return err
}

// Directory is the torrent's d.directory: the folder it is pointed at (for a
// multi-file torrent, its own folder). Unlike d.base_path it is known for a
// closed download too.
func (c *Client) Directory(ctx context.Context, hash string) (string, error) {
	res, err := c.call(ctx, "d.directory", hash)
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
	_, err := c.call(ctx, "d.check_hash", hash)
	return err
}

// SetLabel sets a torrent's label. The label is a real parameter, so any text
// is allowed here, unlike LoadRaw and LoadMagnet.
func (c *Client) SetLabel(ctx context.Context, hash, label string) error {
	_, err := c.call(ctx, "d.custom1.set", hash, label)
	return err
}

// Erase removes a torrent from rtorrent. It never touches the data.
func (c *Client) Erase(ctx context.Context, hash string) error {
	_, err := c.call(ctx, "d.erase", hash)
	return err
}

// SetDirectory points a torrent at a directory and saves the session. If only
// the save fails the directory has changed; the error then wraps
// ErrSessionSave.
func (c *Client) SetDirectory(ctx context.Context, hash, dir string) error {
	if _, err := c.call(ctx, "d.directory.set", hash, dir); err != nil {
		return err
	}
	if _, err := c.call(ctx, "d.save_full_session", hash); err != nil {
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
	if r, bad := client.BadLabelRune(label); bad {
		return fmt.Errorf("%w: %q contains %q; add the torrent without it and use SetLabel",
			ErrBadLabel, label, r)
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
	_, err = c.call(ctx, method, append([]any{"", data}, extras...)...)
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
	_, err = c.call(ctx, method, append([]any{"", uri}, extras...)...)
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
	res, err := c.call(ctx, "d.custom", hash, "agos")
	if err != nil {
		if IsNoSuchTorrent(err) {
			return false, false, nil
		}
		return false, false, err
	}
	mark, _ := res.(string)
	return true, mark == "1", nil
}

// ConfirmAdded says whether rtorrent holds the torrent with this hash, and
// makes sure it carries the agos mark, the add time and the label. rtorrent
// answers a load with OK even when it dropped the torrent (0.15.5 does for a
// file with no tracker) or when an extra command failed (the torrent then has
// no mark and no label), so the answer to the load proves nothing. A torrent
// that is there without the mark or label gets them now, so call it only for a
// torrent this process loaded (see Held for the read-only look). A timeout is
// passed on so the caller can retry.
func (c *Client) ConfirmAdded(ctx context.Context, hash, label string) (bool, error) {
	res, err := c.call(ctx, "d.custom", hash, "agos")
	if err != nil {
		if IsNoSuchTorrent(err) {
			return false, nil
		}
		return false, err
	}
	if mark, _ := res.(string); mark != "1" {
		if _, err := c.call(ctx, "d.custom.set", hash, "agos", "1"); err != nil {
			return true, err
		}
		if _, err := c.call(ctx, "d.custom.set", hash, "addtime", strconv.FormatInt(c.now().Unix(), 10)); err != nil {
			return true, err
		}
	}
	if label != "" {
		got, err := c.call(ctx, "d.custom1", hash)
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
	res, err := c.call(ctx, "network.xmlrpc.size_limit")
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
	_, err := c.call(ctx, "network.xmlrpc.size_limit.set", "", n)
	return err
}

// DefaultDir is the directory rtorrent downloads into by default.
func (c *Client) DefaultDir(ctx context.Context) (string, error) {
	res, err := c.call(ctx, "directory.default")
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
	res, err := c.call(ctx, "system.pid")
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
		if res, err = c.call(ctx, method); err != nil {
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
	if _, err := c.call(ctx, "throttle.global_down.max_rate.set_kb", "", downKB); err != nil {
		return err
	}
	_, err := c.call(ctx, "throttle.global_up.max_rate.set_kb", "", upKB)
	return err
}

func (c *Client) intOf(ctx context.Context, method, hash string) (int64, error) {
	res, err := c.call(ctx, method, hash)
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
func (c *Client) CheckState(ctx context.Context, hash string) (client.CheckState, error) {
	var s client.CheckState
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
			return client.CheckState{}, err
		}
		f.set(n)
	}
	return s, nil
}

// restartPause is how long a torrent stays closed before its check is asked
// for again. Asked for at once, the check often went straight back to being
// queued and never run (five of seven on 2026-12-05); closed for a few seconds
// first, each one ran.
var restartPause = 3 * time.Second

// RestartCheck takes a torrent's hash check out of rtorrent's queue and puts
// it back: stop, close, wait, then start it if it was started (rtorrent checks
// it first) or check it if it was not.
func (c *Client) RestartCheck(ctx context.Context, hash string) error {
	started, err := c.intOf(ctx, "d.state", hash)
	if err != nil {
		return err
	}
	if err := c.Stop(ctx, hash); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		// Agos is shutting down: put the torrent back now, so it is not left stopped with no check.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
	case <-time.After(restartPause):
	}
	if started != 0 {
		return c.Start(ctx, hash)
	}
	return c.Recheck(ctx, hash)
}
