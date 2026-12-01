package rt

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/scgi"
)

// listFallback replaces d.multicall2 on rtorrent versions that no longer
// have it (0.16.16 deprecates it). Confirmed against 0.16.28 in the contract
// task.
var listFallback = "d.multicall.filtered"

const listPrimary = "d.multicall2"

// Client talks to rtorrent through one transport.
type Client struct {
	tr    *scgi.Transport
	now   func() time.Time // the clock for add times; replaced in tests
	limit xmlLimit         // the request size limit rtorrent last confirmed

	mu         sync.Mutex
	listMethod string // the multicall to use; resolved on first List
	resolved   bool

	pmu       sync.Mutex
	protected []string // cleaned absolute paths RemoveTree must not touch
	// defaultKnown: rtorrent's default download folder is among protected.
	// Other folders (the mover's) are protected earlier, so a non-empty list
	// does not mean this.
	defaultKnown bool
	lister       func() []client.Torrent // the current torrents; see SetLister
}

// New returns a client that calls rtorrent through tr.
func New(tr *scgi.Transport) *Client {
	return &Client{tr: tr, now: time.Now, listMethod: listPrimary}
}

// listFields are the d.* commands List asks for, in column order.
var listFields = []string{
	"d.hash=", "d.name=", "d.custom1=", "d.directory=", "d.base_path=", "d.message=",
	"d.size_bytes=", "d.completed_bytes=", "d.up.total=", "d.up.rate=", "d.down.rate=",
	"d.ratio=", "d.custom=addtime", "d.timestamp.finished=", "d.peers_connected=", "d.peers_complete=",
	"d.is_multi_file=", "d.complete=", "d.is_active=", "d.hashing=", "d.custom=agos",
}

// listArgs builds the arguments for the view's multicall. d.multicall.filtered
// takes a filter expression after the view; an empty one matches everything.
func listArgs(method string) []any {
	args := []any{"", "main"}
	if method != listPrimary {
		args = append(args, "")
	}
	for _, f := range listFields {
		args = append(args, f)
	}
	return args
}

// resolveListMethod asks rtorrent once which multicall it has.
func (c *Client) resolveListMethod(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resolved {
		return c.listMethod, nil
	}
	res, err := c.call(ctx, "system.listMethods")
	if err != nil {
		return "", err
	}
	names, ok := res.([]any)
	if !ok {
		return "", fmt.Errorf("rt: system.listMethods returned %T", res)
	}
	if !slices.Contains(names, any(c.listMethod)) {
		c.listMethod = listFallback
	}
	c.resolved = true
	return c.listMethod, nil
}

// List returns every torrent in the main view.
func (c *Client) List(ctx context.Context) ([]client.Torrent, error) {
	method, err := c.resolveListMethod(ctx)
	if err != nil {
		return nil, err
	}
	res, err := c.call(ctx, method, listArgs(method)...)
	if err != nil {
		return nil, err
	}
	rows, ok := res.([]any)
	if !ok {
		return nil, fmt.Errorf("rt: %s returned %T", method, res)
	}
	out := make([]client.Torrent, 0, len(rows))
	for i, r := range rows {
		cols, ok := r.([]any)
		if !ok || len(cols) != len(listFields) {
			return nil, fmt.Errorf("rt: row %d is not %d columns", i, len(listFields))
		}
		t, err := parseRow(cols)
		if err != nil {
			return nil, fmt.Errorf("rt: row %d: %w", i, err)
		}
		out = append(out, t)
	}
	return out, nil
}

// rowReader pulls typed values from a row and remembers the first error.
type rowReader struct {
	cols []any
	i    int
	err  error
}

func (r *rowReader) next() any {
	v := r.cols[r.i]
	r.i++
	return v
}

func (r *rowReader) str() string {
	v := r.next()
	s, ok := v.(string)
	if !ok && r.err == nil {
		r.err = fmt.Errorf("column %d: want string, got %T", r.i-1, v)
	}
	return s
}

func (r *rowReader) int() int64 {
	v := r.next()
	switch x := v.(type) {
	case int64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	}
	if r.err == nil {
		r.err = fmt.Errorf("column %d: want integer, got %T", r.i-1, v)
	}
	return 0
}

func (r *rowReader) flag() bool { return r.int() != 0 }

func parseRow(cols []any) (client.Torrent, error) {
	r := &rowReader{cols: cols}
	var t client.Torrent
	t.Hash, t.Name, t.Label = r.str(), r.str(), r.str()
	t.Dir, t.BasePath, t.Message = r.str(), r.str(), r.str()
	t.Size, t.Done, t.UpTotal = r.int(), r.int(), r.int()
	t.UpRate, t.DownRate = r.int(), r.int()
	t.Ratio = float64(r.int()) / 1000
	t.Added = parseInt(r.str())
	t.Finished = r.int()
	t.Peers = int(r.int())
	t.Seeds = int(r.int())
	t.Multi, t.Complete, t.Active, t.Hashing = r.flag(), r.flag(), r.flag(), r.flag()
	t.AppAdded = r.str() == "1"
	if r.err != nil {
		return client.Torrent{}, r.err
	}
	t.Status = DeriveStatus(t)
	return t, nil
}

// parseInt reads a custom field; empty or malformed means 0.
// parseInt reads a number stored as text. ruTorrent writes its add time with a
// trailing newline, so surrounding space is dropped first.
func parseInt(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
