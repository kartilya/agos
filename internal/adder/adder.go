// Package adder is the one path that puts a torrent into rtorrent: fetch a
// link, queue the load, confirm rtorrent kept it, then mark it as Agos's and
// write the Activity line. The add dialog and the follow engine share it.
package adder

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/state"
	"getagos.app/agos/internal/torrentfile"
	"getagos.app/agos/internal/xmlrpc"
)

const (
	// MaxTorrentBytes is the most of a file rtorrent's request limit is ever
	// raised for.
	MaxTorrentBytes = 128 << 20
	limitMargin     = 1 << 20   // room above the file for the rest of the request
	defaultXMLLimit = 512 << 10 // assumed until the real limit is read
	maxLinkBytes    = 32 << 20
	linkTimeout     = 20 * time.Second
	maxRedirects    = 5
)

// Plain reasons, shown to the person as they are.
const (
	NotTorrent   = "Not a torrent file"
	TooLarge     = "Too large for rtorrent"
	LinkFailed   = "Couldn't download the link"
	LinkTooLarge = "The file at the link is too large"
	NotALink     = "Not a link Agos can add"

	AlreadyHereText = "Already in rtorrent, added by another program, so Agos left it as it is."
)

// Outcomes of a Result.
const (
	Added       = "added"
	AlreadyHere = "already_here"
	Failed      = "failed"
)

// Result says what became of one torrent. For Enqueue "added" means accepted
// and queued; for Add it means rtorrent loaded and kept it.
type Result struct{ Hash, Name, Outcome, Reason string }

// Config is what an Adder needs. HTTP and Logger are optional.
type Config struct {
	RT     *rt.Client
	Queue  *queue.Queue
	DB     *db.DB
	Store  *state.Store
	Clock  func() time.Time
	HTTP   *http.Client
	Logger *slog.Logger
}

// Adder is safe for concurrent use. Share one between everything that adds,
// so the claim on a recently queued hash covers them all.
type Adder struct {
	rt     *rt.Client
	queue  *queue.Queue
	db     *db.DB
	store  *state.Store
	clock  func() time.Time
	http   *http.Client
	log    *slog.Logger
	limit  xmlLimit
	recent recentAdds
}

// New returns an Adder.
func New(c Config) *Adder {
	a := &Adder{rt: c.RT, queue: c.Queue, db: c.DB, store: c.Store, clock: c.Clock, http: c.HTTP, log: c.Logger}
	if a.clock == nil {
		a.clock = time.Now
	}
	if a.log == nil {
		a.log = slog.Default()
	}
	if a.http == nil {
		a.http = &http.Client{
			Timeout: linkTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > maxRedirects {
					return errors.New("too many redirects")
				}
				return checkScheme(req.URL)
			},
		}
	}
	return a
}

func checkScheme(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("not an http link")
	}
	return nil
}

// ParseFile reads a torrent file's info-hash and name. reason is empty on
// success, else the plain reason it can't be added.
func ParseFile(data []byte) (hash, name, reason string) {
	hash, name, err := torrentfile.InfoHash(data)
	if err != nil {
		return "", "", NotTorrent
	}
	if tooLargeToLoad(int64(len(data))) {
		return "", "", TooLarge
	}
	return hash, name, ""
}

// Fetch downloads the torrent file a link leads to and reads its info-hash
// and name. The link carries a passkey, so no error ever holds it: each is one
// of the plain reasons above.
func (a *Adder) Fetch(ctx context.Context, link string) (data []byte, name, hash string, err error) {
	u, perr := url.Parse(link)
	if perr != nil || u.Host == "" || checkScheme(u) != nil {
		return nil, "", "", errors.New(NotALink)
	}
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if rerr != nil {
		return nil, "", "", errors.New(LinkFailed)
	}
	req.Header.Set("User-Agent", "Agos")
	res, derr := a.http.Do(req)
	if derr != nil {
		return nil, "", "", errors.New(LinkFailed)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, "", "", errors.New(LinkFailed)
	}
	data, rerr = io.ReadAll(io.LimitReader(res.Body, maxLinkBytes+1))
	switch {
	case rerr != nil:
		return nil, "", "", errors.New(LinkFailed)
	case len(data) > maxLinkBytes:
		return nil, "", "", errors.New(LinkTooLarge)
	}
	hash, name, reason := ParseFile(data)
	if reason != "" {
		return nil, "", "", errors.New(reason)
	}
	return data, name, hash, nil
}

// Present reports whether rtorrent holds the hash: the store first, then
// rtorrent itself, read-only.
func (a *Adder) Present(ctx context.Context, hash string) (bool, error) {
	if _, here := a.store.Get(hash); here {
		return true, nil
	}
	present, _, err := a.rt.Held(ctx, hash)
	return present, err
}

// Forget drops the claim on a hash: it was erased through Agos, so a re-add
// must load again.
//
// A nil Adder does nothing, so a bare server built by a test needs none.
func (a *Adder) Forget(hash string) {
	if a != nil {
		a.recent.forget(hash)
	}
}

// Enqueue queues a torrent file for loading and returns at once. "added" means
// accepted: the load happens in the queue. A hash rtorrent already holds, or
// one queued in the last ten minutes, is "already_here" and loads nothing.
func (a *Adder) Enqueue(data []byte, name, hash string, start bool, label, detail string) Result {
	return a.enqueue(data, "", name, hash, start, label, detail)
}

// EnqueueMagnet is Enqueue for a magnet link.
func (a *Adder) EnqueueMagnet(magnet, name, hash string, start bool, label, detail string) Result {
	return a.enqueue(nil, magnet, name, hash, start, label, detail)
}

func (a *Adder) enqueue(data []byte, magnet, name, hash string, start bool, label, detail string) Result {
	r, _ := a.submit(data, magnet, name, hash, start, label, detail)
	return r
}

func (a *Adder) submit(data []byte, magnet, name, hash string, start bool, label, detail string) (Result, string) {
	r := Result{Hash: hash, Name: name}
	if _, here := a.store.Get(hash); here || !a.recent.claim(hash, a.clock()) {
		r.Outcome = AlreadyHere
		return r, ""
	}
	r.Outcome = Added
	return r, a.queue.Enqueue(a.action(data, magnet, name, hash, start, label, detail))
}

// Add queues the load and waits for the queue to finish it, so the result says
// whether rtorrent kept the torrent. It is safe to call for a hash rtorrent
// holds or that is already queued: that is "already_here".
func (a *Adder) Add(ctx context.Context, data []byte, name, hash string, start bool, label, detail string) Result {
	return a.wait(ctx, data, "", name, hash, start, label, detail)
}

// AddMagnet is Add for a magnet link.
func (a *Adder) AddMagnet(ctx context.Context, magnet, name, hash string, start bool, label, detail string) Result {
	return a.wait(ctx, nil, magnet, name, hash, start, label, detail)
}

func (a *Adder) wait(ctx context.Context, data []byte, magnet, name, hash string, start bool, label, detail string) Result {
	r, id := a.submit(data, magnet, name, hash, start, label, detail)
	if id == "" {
		return r
	}
	u, err := a.queue.Wait(ctx, id)
	switch {
	case err != nil:
		r.Outcome, r.Reason = Failed, "Agos stopped before the torrent was loaded"
	case u.State == queue.StateFailed:
		r.Outcome, r.Reason = Failed, u.Error
	case u.Error == AlreadyHereText:
		r.Outcome, r.Reason = AlreadyHere, AlreadyHereText
	}
	return r
}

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

// recentAdds remembers, for a while, the torrents this process has queued to
// add. "added" means queued, and rtorrent may not have loaded a torrent yet
// when the same file is sent again (a retry after a lost answer): the repeat is
// reported as already here and is not loaded twice. The zero value is ready to
// use.
type recentAdds struct {
	mu   sync.Mutex
	seen map[string]time.Time // upper-case hash to when it stops counting
}

const recentAddsFor = 10 * time.Minute

// claim records the hash and reports true, or reports false when it was
// already claimed and has not expired. One call decides, so concurrent
// requests with the same file load it once.
func (r *recentAdds) claim(hash string, now time.Time) bool {
	hash = strings.ToUpper(hash)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[string]time.Time{}
	}
	if until, ok := r.seen[hash]; ok && now.Before(until) {
		return false
	}
	r.seen[hash] = now.Add(recentAddsFor)
	for h, until := range r.seen { // expired entries do not pile up
		if !now.Before(until) {
			delete(r.seen, h)
		}
	}
	return true
}

// forget drops the hash: its load failed, or it was erased through Agos.
func (r *recentAdds) forget(hash string) {
	r.mu.Lock()
	delete(r.seen, strings.ToUpper(hash))
	r.mu.Unlock()
}

// loadFile loads a torrent file, first raising rtorrent's request limit when
// the file's request is over the limit last confirmed. The limit is recorded
// only once rtorrent accepted it, and it is never lowered. A refusal that is
// not a timeout, for a file too big for rtorrent's default, may mean rtorrent
// restarted and forgot the raise: raise again and try once more. rtorrent
// refusing the raise (0.16.28 caps the limit at 64 MiB) or still refusing the
// request after it ends as TooLarge, never in rtorrent's own words.
func (a *Adder) loadFile(ctx context.Context, data []byte, start bool, label string) error {
	c := a.rt
	size := int64(len(data))
	raise := func() error {
		have, err := c.XMLRPCLimit(ctx)
		if err != nil {
			return err
		}
		if have < neededLimit(size) {
			if err := c.SetXMLRPCLimit(ctx, neededLimit(size)); err != nil {
				return raiseRefused(err)
			}
			have = neededLimit(size)
		}
		a.limit.set(have)
		return nil
	}
	if RequestSize(size) > a.limit.get() {
		if err := raise(); err != nil {
			return err
		}
	}
	err := c.LoadRaw(ctx, data, start, label)
	if err != nil && !errors.Is(err, scgi.ErrTimeout) && RequestSize(size) > defaultXMLLimit {
		if rerr := raise(); rerr != nil {
			return rerr
		}
		err = c.LoadRaw(ctx, data, start, label)
	}
	return refusal(err)
}

// raiseRefused is the reason when rtorrent refuses to raise its limit: any
// fault from it means the file needs more than rtorrent will accept.
func raiseRefused(err error) error {
	var f *xmlrpc.Fault
	if errors.As(err, &f) {
		return errors.New(TooLarge)
	}
	return err
}

// refusal turns a fault from rtorrent about the size of a request or of the
// limit into the plain reason; any other error is returned as it is.
func refusal(err error) error {
	var f *xmlrpc.Fault
	if errors.As(err, &f) && (f.Code == -509 || strings.Contains(f.Message, "size limit")) {
		return errors.New(TooLarge)
	}
	return err
}

// How long a load waits for rtorrent to list the torrent it was just given,
// and how often it looks. rtorrent registers a loaded torrent within a few
// milliseconds; the wait only covers a busy rtorrent. Variables so tests can
// shorten them.
var (
	LoadSettle = 3 * time.Second
	LoadPoll   = 50 * time.Millisecond
)

// alreadyHere ends an add action without error: rtorrent holds a torrent
// with this hash that Agos did not add. Nothing is written to it.
type alreadyHere struct{}

func (alreadyHere) Error() string    { return AlreadyHereText }
func (alreadyHere) DoneNote() string { return AlreadyHereText }

// action loads one torrent and confirms rtorrent kept it. The database mark
// and the activity entry are written only after the confirmation: rtorrent
// answers a load with OK even when it drops the torrent. A retry after a
// timeout first looks for the torrent, so it is never loaded twice.
func (a *Adder) action(data []byte, magnet, name, hash string, start bool, label, detail string) queue.Action {
	c := a.rt
	noTracker := !torrentfile.HasTracker(data)
	if magnet != "" {
		noTracker = !torrentfile.MagnetHasTracker(magnet)
	}
	sent := false // a load was sent by an earlier attempt of this action
	return queue.Action{Kind: "add", Hash: hash, Label: "Add " + name, Do: func(ctx context.Context) (err error) {
		// A load that fails is not remembered, so the person can send it again.
		defer func() {
			if err != nil {
				a.recent.forget(hash)
			}
		}()
		// Look first, changing nothing. A torrent with Agos's mark is this
		// action's own earlier attempt (a reply was lost): carry on to the
		// confirmation. One without it came from another client (ruTorrent,
		// autodl) after the request was accepted: leave it exactly as it is.
		present, marked, err := c.Held(ctx, hash)
		if err != nil {
			return err
		}
		if present && !marked && !sent {
			return alreadyHere{}
		}
		if present { // our own earlier attempt: set what a failed extra missed
			if present, err = c.ConfirmLoaded(ctx, hash, label); err != nil {
				return err
			}
		}
		if !present { // absent, or removed since we looked: load it
			sent = true
			if magnet != "" {
				err = c.LoadMagnet(ctx, magnet, start, label)
			} else {
				err = a.loadFile(ctx, data, start, label)
			}
			if err != nil {
				return err
			}
			var there bool
			deadline := time.Now().Add(LoadSettle)
			for {
				if there, err = c.ConfirmLoaded(ctx, hash, label); err != nil {
					return err
				}
				if there || !time.Now().Before(deadline) {
					break
				}
				select {
				case <-time.After(LoadPoll):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if !there {
				msg := "rtorrent didn't keep this torrent."
				if noTracker {
					msg += " It has no tracker, and this version of rtorrent drops such torrents."
				}
				return errors.New(msg)
			}
		}
		data = nil
		now := a.clock().Unix()
		if err := a.db.MarkAdded(hash, now); err != nil {
			a.log.Error("recording an added torrent", "hash", hash, "err", err)
		}
		if _, err := a.db.AddActivity(db.Activity{At: now, Kind: "added", Hash: hash, Name: name, Detail: detail}); err != nil {
			a.log.Error("writing activity", "kind", "added", "hash", hash, "err", err)
		}
		return nil
	}}
}

// envelopeAllowance covers the XML around a file in a load call: the method
// name, the label and the extra commands.
const envelopeAllowance = 64 << 10

// RequestSize is how large the load call for an n-byte file is on the wire:
// XML-RPC sends the file as base64, 4/3 its size, inside an XML envelope.
func RequestSize(n int64) int64 { return 4*((n+2)/3) + envelopeAllowance }

// neededLimit is the request size limit to set for an n-byte file: the
// request and a margin.
func neededLimit(n int64) int64 { return RequestSize(n) + limitMargin }

// tooLargeToLoad reports whether the limit an n-byte file needs is past what
// Agos will ask rtorrent for.
func tooLargeToLoad(n int64) bool { return neededLimit(n) > MaxTorrentBytes }
