package rt

import (
	"context"

	"getagos.app/agos/internal/client"
)

var (
	_ client.Client    = (*Client)(nil)
	_ client.OwnMarker = (*Client)(nil)
)

// Kind is the backend's kind.
func (c *Client) Kind() client.Kind { return client.KindRtorrent }

// Name is what a person calls the backend.
func (c *Client) Name() string { return "rtorrent" }

// Capabilities: rtorrent has every optional feature.
func (c *Client) Capabilities() client.Capabilities {
	return client.Capabilities{
		Mover: true, Unstick: true, RutorrentImport: true, Disks: true,
		TrackerToggle: true, TorrentFile: true, Comment: true,
	}
}

// CheckLabel reports whether a label can go into a load command; see LoadRaw.
func (c *Client) CheckLabel(label string) error { return checkLabel(label) }

// call is the one place rt talks to rtorrent. It makes a missing torrent match
// client.ErrNotFound and leaves the error's text and chain as they were. A
// no-answer error already matches client.ErrUnavailable (scgi.ErrTimeout does).
func (c *Client) call(ctx context.Context, method string, args ...any) (any, error) {
	res, err := c.tr.Call(ctx, method, args...)
	if err == nil {
		return res, nil
	}
	if IsNoSuchTorrent(err) {
		return res, &also{err: err, is: client.ErrNotFound}
	}
	return res, err
}

// also is err that additionally matches one neutral error. Its text is err's.
type also struct {
	err error
	is  error
}

func (a *also) Error() string        { return a.err.Error() }
func (a *also) Unwrap() error        { return a.err }
func (a *also) Is(target error) bool { return target == a.is }
