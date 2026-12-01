package rt

import (
	"context"
	"errors"
	"strings"
	"sync"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/xmlrpc"
)

const (
	// TooLarge is the plain reason for a torrent file rtorrent can't be given.
	TooLarge = "Too large for rtorrent"

	// MaxTorrentBytes is the most of a file rtorrent's request limit is ever
	// raised for.
	MaxTorrentBytes = 128 << 20
	// LimitMargin is the room above a file's request when the limit is raised.
	LimitMargin = 1 << 20

	defaultXMLLimit = 512 << 10 // assumed until the real limit is read
	// envelopeAllowance covers the XML around a file in a load call: the method
	// name, the label and the extra commands.
	envelopeAllowance = 64 << 10
)

// RequestSize is how large the load call for an n-byte file is on the wire:
// XML-RPC sends the file as base64, 4/3 its size, inside an XML envelope.
func RequestSize(n int64) int64 { return 4*((n+2)/3) + envelopeAllowance }

// NeededLimit is the request size limit to set for an n-byte file: the
// request and a margin.
func NeededLimit(n int64) int64 { return RequestSize(n) + LimitMargin }

// tooLargeError is TooLarge as an error whose text is for the person.
type tooLargeError struct{}

func (tooLargeError) Error() string    { return TooLarge }
func (tooLargeError) UserText() string { return TooLarge }

// xmlLimit is the request size limit rtorrent last confirmed to Agos, set
// only after a raise succeeded. Zero means unknown, which is rtorrent's
// default.
type xmlLimit struct {
	mu        sync.Mutex
	confirmed int64
}

func (l *xmlLimit) get() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.confirmed == 0 {
		return defaultXMLLimit
	}
	return l.confirmed
}

func (l *xmlLimit) set(n int64) {
	l.mu.Lock()
	l.confirmed = n
	l.mu.Unlock()
}

// Present reports whether rtorrent holds the hash, changing nothing.
func (c *Client) Present(ctx context.Context, hash string) (bool, error) {
	present, _, err := c.Held(ctx, hash)
	return present, err
}

// AddFile loads a torrent file, first raising rtorrent's request limit when
// the file's request is over the limit last confirmed. The limit is recorded
// only once rtorrent accepted it, and it is never lowered. A refusal that is
// not a timeout, for a file too big for rtorrent's default, may mean rtorrent
// restarted and forgot the raise: raise again and try once more. rtorrent
// refusing the raise (0.16.28 caps the limit at 64 MiB) or still refusing the
// request after it ends as TooLarge, never in rtorrent's own words.
func (c *Client) AddFile(ctx context.Context, data []byte, hash string, o client.AddOptions) error {
	size := int64(len(data))
	raise := func() error {
		have, err := c.XMLRPCLimit(ctx)
		if err != nil {
			return err
		}
		if have < NeededLimit(size) {
			if err := c.SetXMLRPCLimit(ctx, NeededLimit(size)); err != nil {
				return raiseRefused(err)
			}
			have = NeededLimit(size)
		}
		c.limit.set(have)
		return nil
	}
	if RequestSize(size) > c.limit.get() {
		if err := raise(); err != nil {
			return err
		}
	}
	err := c.LoadRaw(ctx, data, o.Start, o.Label)
	if err != nil && !errors.Is(err, scgi.ErrTimeout) && RequestSize(size) > defaultXMLLimit {
		if rerr := raise(); rerr != nil {
			return rerr
		}
		err = c.LoadRaw(ctx, data, o.Start, o.Label)
	}
	return sizeRefusal(err)
}

// AddMagnet loads a magnet link.
func (c *Client) AddMagnet(ctx context.Context, uri, _ string, o client.AddOptions) error {
	return c.LoadMagnet(ctx, uri, o.Start, o.Label)
}

// raiseRefused is the reason when rtorrent refuses to raise its limit: any
// fault from it means the file needs more than rtorrent will accept.
func raiseRefused(err error) error {
	var f *xmlrpc.Fault
	if errors.As(err, &f) {
		return tooLargeError{}
	}
	return err
}

// sizeRefusal turns a fault from rtorrent about the size of a request or of the
// limit into the plain reason; any other error is returned as it is.
func sizeRefusal(err error) error {
	var f *xmlrpc.Fault
	if errors.As(err, &f) && (f.Code == -509 || strings.Contains(f.Message, "size limit")) {
		return tooLargeError{}
	}
	return err
}
