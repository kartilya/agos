package rt

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// File is one file of a torrent.
type File struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Done     int64  `json:"done"`
	Priority int    `json:"priority"`
}

// Peer is one connected peer. Progress is a percentage.
type Peer struct {
	Address  string `json:"address"`
	Client   string `json:"client"`
	DownRate int64  `json:"downRate"`
	UpRate   int64  `json:"upRate"`
	Progress int    `json:"progress"`
	// Encrypted says the connection is encrypted; Incoming that the peer
	// connected to us (so the port is reachable from outside).
	Encrypted bool `json:"encrypted"`
	Incoming  bool `json:"incoming"`
}

// Tracker is one tracker of a torrent. rtorrent keeps no message per
// tracker, so Message is the torrent's own message, set on the enabled
// tracker contacted most recently.
type Tracker struct {
	URL          string `json:"url"`
	Enabled      bool   `json:"enabled"`
	Seeders      int    `json:"seeders"`
	Leechers     int    `json:"leechers"`
	LastAnnounce int64  `json:"lastAnnounce"`
	Message      string `json:"message"`
}

// multicall runs f.multicall, p.multicall or t.multicall for one torrent and
// checks each row has one column per field.
func (c *Client) multicall(ctx context.Context, method, hash string, fields []string) ([]*rowReader, error) {
	args := []any{hash, ""}
	for _, f := range fields {
		args = append(args, f)
	}
	res, err := c.tr.Call(ctx, method, args...)
	if err != nil {
		return nil, err
	}
	rows, ok := res.([]any)
	if !ok {
		return nil, fmt.Errorf("rt: %s returned %T", method, res)
	}
	out := make([]*rowReader, len(rows))
	for i, r := range rows {
		cols, ok := r.([]any)
		if !ok || len(cols) != len(fields) {
			return nil, fmt.Errorf("rt: %s row %d is not %d columns", method, i, len(fields))
		}
		out[i] = &rowReader{cols: cols}
	}
	return out, nil
}

// Files lists a torrent's files. rtorrent has no completed-bytes command, so
// Done is the file's size scaled by its completed share of chunks.
func (c *Client) Files(ctx context.Context, hash string) ([]File, error) {
	rows, err := c.multicall(ctx, "f.multicall", hash,
		[]string{"f.path=", "f.size_bytes=", "f.completed_chunks=", "f.size_chunks=", "f.priority="})
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(rows))
	for _, r := range rows {
		var f File
		f.Path, f.Size = r.str(), r.int()
		done, chunks := r.int(), r.int()
		f.Priority = int(r.int())
		if r.err != nil {
			return nil, r.err
		}
		switch {
		case chunks <= 0:
		case done >= chunks:
			f.Done = f.Size
		default:
			f.Done = int64(float64(f.Size) * float64(done) / float64(chunks))
		}
		out = append(out, f)
	}
	return out, nil
}

// Peers lists a torrent's connected peers.
func (c *Client) Peers(ctx context.Context, hash string) ([]Peer, error) {
	rows, err := c.multicall(ctx, "p.multicall", hash,
		[]string{"p.address=", "p.client_version=", "p.down_rate=", "p.up_rate=", "p.completed_percent=",
			"p.is_encrypted=", "p.is_incoming="})
	if err != nil {
		return nil, err
	}
	out := make([]Peer, 0, len(rows))
	for _, r := range rows {
		var p Peer
		p.Address, p.Client = r.str(), r.str()
		p.DownRate, p.UpRate = r.int(), r.int()
		p.Progress = int(r.int())
		p.Encrypted, p.Incoming = r.flag(), r.flag()
		if r.err != nil {
			return nil, r.err
		}
		out = append(out, p)
	}
	return out, nil
}

// Trackers lists a torrent's trackers.
func (c *Client) Trackers(ctx context.Context, hash string) ([]Tracker, error) {
	rows, err := c.multicall(ctx, "t.multicall", hash,
		[]string{"t.url=", "t.is_enabled=", "t.scrape_complete=", "t.scrape_incomplete=", "t.activity_time_last="})
	if err != nil {
		return nil, err
	}
	out := make([]Tracker, 0, len(rows))
	for _, r := range rows {
		var t Tracker
		t.URL, t.Enabled = r.str(), r.flag()
		t.Seeders, t.Leechers = int(r.int()), int(r.int())
		t.LastAnnounce = r.int()
		if r.err != nil {
			return nil, r.err
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return out, nil
	}
	res, err := c.tr.Call(ctx, "d.message", hash)
	if err != nil {
		return nil, err
	}
	msg, _ := res.(string)
	best := -1
	for i, t := range out {
		if t.Enabled && (best < 0 || t.LastAnnounce > out[best].LastAnnounce) {
			best = i
		}
	}
	if best >= 0 {
		out[best].Message = msg
	}
	return out, nil
}

// Info is what rtorrent knows about a torrent beyond its row in the list.
type Info struct {
	// Comment is the comment in the .torrent file, as ruTorrent recorded it
	// when it added the torrent; "" for a torrent added any other way.
	Comment string `json:"comment"`
	Private bool   `json:"private"`
	// Created is when the .torrent file was made; 0 if it does not say.
	Created int64 `json:"created"`
	// Downloaded counts every byte received, so it can pass the size.
	Downloaded int64 `json:"downloaded"`
}

// ruTorrent stores the comment in d.custom2 behind this marker, URL-encoded.
const commentMarker = "VRS24mrker"

// Info reads a torrent's comment, private flag, creation date and download total.
func (c *Client) Info(ctx context.Context, hash string) (Info, error) {
	methods := []string{"d.custom2", "d.is_private", "d.creation_date", "d.down.total"}
	calls := make([]any, len(methods))
	for i, m := range methods {
		calls[i] = map[string]any{"methodName": m, "params": []any{hash}}
	}
	res, err := c.tr.Call(ctx, "system.multicall", calls)
	if err != nil {
		return Info{}, err
	}
	answers, ok := res.([]any)
	if !ok || len(answers) != len(methods) {
		return Info{}, fmt.Errorf("rt: system.multicall returned %T for %d calls", res, len(methods))
	}
	cols := make([]any, len(answers))
	for i, a := range answers {
		wrapped, ok := a.([]any) // a fault is a struct
		if !ok || len(wrapped) != 1 {
			return Info{}, fmt.Errorf("rt: %s was refused", methods[i])
		}
		cols[i] = wrapped[0]
	}
	r := &rowReader{cols: cols}
	var in Info
	raw := r.str()
	in.Private, in.Created, in.Downloaded = r.flag(), r.int(), r.int()
	if r.err != nil {
		return Info{}, r.err
	}
	if enc, ok := strings.CutPrefix(raw, commentMarker); ok {
		if text, err := url.PathUnescape(enc); err == nil {
			in.Comment = strings.TrimSpace(text)
		}
	}
	return in, nil
}

// TorrentFile is the path of the .torrent file rtorrent keeps for a torrent,
// on rtorrent's machine.
func (c *Client) TorrentFile(ctx context.Context, hash string) (string, error) {
	res, err := c.tr.Call(ctx, "d.loaded_file", hash)
	if err != nil {
		return "", err
	}
	if p, _ := res.(string); p != "" {
		return p, nil
	}
	// A torrent loaded from data (load.raw, as Agos and ruTorrent add them)
	// has no loaded file until rtorrent restarts, but rtorrent keeps its
	// .torrent in the session folder under the hash all the same.
	res, err = c.tr.Call(ctx, "session.path")
	if err != nil {
		return "", err
	}
	dir, _ := res.(string)
	if dir == "" {
		return "", nil
	}
	return path.Join(dir, strings.ToUpper(hash)+".torrent"), nil
}

// item names one file or tracker of a torrent the way rtorrent's f.* and t.*
// commands want it: "HASH:f3", "HASH:t0".
func item(hash, kind string, index int) string {
	return fmt.Sprintf("%s:%s%d", hash, kind, index)
}

// saveSession saves one torrent's session after a change, so the change
// survives rtorrent restarting.
func (c *Client) saveSession(ctx context.Context, hash string) error {
	if _, err := c.tr.Call(ctx, "d.save_full_session", hash); err != nil {
		return fmt.Errorf("%w: %v", ErrSessionSave, err)
	}
	return nil
}

// Announce asks a torrent's trackers again now. rtorrent does nothing for a
// torrent that is stopped.
func (c *Client) Announce(ctx context.Context, hash string) error {
	_, err := c.tr.Call(ctx, "d.tracker_announce", hash)
	return err
}

// SetTrackerEnabled switches one tracker of a torrent on or off, by its place
// in the list Trackers returns.
func (c *Client) SetTrackerEnabled(ctx context.Context, hash string, index int, on bool) error {
	v := int64(0)
	if on {
		v = 1
	}
	if _, err := c.tr.Call(ctx, "t.is_enabled.set", item(hash, "t", index), v); err != nil {
		return err
	}
	return c.saveSession(ctx, hash)
}

// AddTracker adds a tracker to a torrent in the given group (tier). rtorrent
// has no command that removes one.
func (c *Client) AddTracker(ctx context.Context, hash string, group int, url string) error {
	if _, err := c.tr.Call(ctx, "d.tracker.insert", hash, int64(group), url); err != nil {
		return err
	}
	return c.saveSession(ctx, hash)
}

// File priorities, as rtorrent numbers them.
const (
	PrioritySkip   = 0
	PriorityNormal = 1
	PriorityHigh   = 2
)

// SetFilePriorities gives the files at these places in the list Files returns
// one priority, then has rtorrent act on it.
func (c *Client) SetFilePriorities(ctx context.Context, hash string, indexes []int, priority int) error {
	for _, i := range indexes {
		if _, err := c.tr.Call(ctx, "f.priority.set", item(hash, "f", i), int64(priority)); err != nil {
			return err
		}
	}
	return c.applyPriorities(ctx, hash)
}

// SetAllFilePriorities gives every file of a torrent one priority in a single
// call, however many files it has.
func (c *Client) SetAllFilePriorities(ctx context.Context, hash string, priority int) error {
	if _, err := c.tr.Call(ctx, "f.multicall", hash, "", fmt.Sprintf("f.priority.set=%d", priority)); err != nil {
		return err
	}
	return c.applyPriorities(ctx, hash)
}

// applyPriorities makes rtorrent work out again which pieces it wants; until
// then a changed priority is only a number.
func (c *Client) applyPriorities(ctx context.Context, hash string) error {
	if _, err := c.tr.Call(ctx, "d.update_priorities", hash); err != nil {
		return err
	}
	return c.saveSession(ctx, hash)
}

// TrackerHosts names the tracker of each of these torrents by host, in one
// call to rtorrent: the first tracker that is switched on, or the first one
// when none is. A torrent with no tracker, or one rtorrent no longer has, is
// left out. Only the host is kept: a tracker's address can hold a passkey.
func (c *Client) TrackerHosts(ctx context.Context, hashes []string) (map[string]string, error) {
	if len(hashes) == 0 {
		return map[string]string{}, nil
	}
	calls := make([]any, len(hashes))
	for i, h := range hashes {
		calls[i] = map[string]any{"methodName": "t.multicall", "params": []any{h, "", "t.url=", "t.is_enabled="}}
	}
	res, err := c.tr.Call(ctx, "system.multicall", calls)
	if err != nil {
		return nil, err
	}
	answers, ok := res.([]any)
	if !ok || len(answers) != len(hashes) {
		return nil, fmt.Errorf("rt: system.multicall returned %T for %d calls", res, len(hashes))
	}
	out := make(map[string]string, len(hashes))
	for i, a := range answers {
		wrapped, ok := a.([]any) // a fault is a struct: that torrent is gone
		if !ok || len(wrapped) != 1 {
			continue
		}
		rows, _ := wrapped[0].([]any)
		first, on := "", ""
		for _, r := range rows {
			cols, ok := r.([]any)
			if !ok || len(cols) != 2 {
				continue
			}
			rr := &rowReader{cols: cols}
			host, enabled := trackerHost(rr.str()), rr.flag()
			if rr.err != nil || host == "" {
				continue
			}
			if first == "" {
				first = host
			}
			if enabled && on == "" {
				on = host
			}
		}
		if on == "" {
			on = first
		}
		if on != "" {
			out[hashes[i]] = on
		}
	}
	return out, nil
}

// trackerHost is the host name in a tracker's address, in lower case and
// without a port. It is "" for an address with none, such as rtorrent's
// "dht://" entry.
func trackerHost(addr string) string {
	u, err := url.Parse(strings.TrimSpace(addr))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
