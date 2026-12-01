package rt

import (
	"context"
	"errors"
	"fmt"
	"path"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/xmlrpc"
)

const (
	// StartingMessage is what a removal with data says until rtorrent's
	// default download folder is known.
	StartingMessage = "Agos hasn't finished starting; try again in a moment."
	sharedMessage   = "Other torrents keep files in the same folder, so Agos won't delete it. Remove the torrent without its data."
)

// SetLister tells the client where to read the current torrents from. A
// removal with data judges from it whether another torrent keeps files in the
// same folder; without a lister it refuses to delete anything.
func (c *Client) SetLister(f func() []client.Torrent) {
	c.pmu.Lock()
	c.lister = f
	c.pmu.Unlock()
}

func (c *Client) listed() ([]client.Torrent, bool) {
	c.pmu.Lock()
	f := c.lister
	c.pmu.Unlock()
	if f == nil {
		return nil, false
	}
	return f(), true
}

// RefusedError is a removal Agos won't start. Its text is for the person.
type RefusedError struct{ Msg string }

func (e *RefusedError) Error() string    { return e.Msg }
func (e *RefusedError) UserText() string { return e.Msg }

// KeptError is a removal with data that stopped before it changed anything:
// the torrent is still in rtorrent (or was already gone) and no file was
// deleted. Msg says why and where the files are. A timeout stays a timeout so
// the queue retries.
type KeptError struct {
	Msg string
	Err error // the timeout, if it is one
}

func (e *KeptError) Error() string    { return e.Msg }
func (e *KeptError) UserText() string { return e.Msg }
func (e *KeptError) Unwrap() error    { return e.Err }

// GiveUpMessage is what the queue shows when it stops retrying a timeout.
func (e *KeptError) GiveUpMessage() string { return e.Msg }

// FilesLeftError is a removal that got as far as erasing the torrent but not
// as far as deleting its files. It stays a timeout (if Err is one) so the
// queue keeps retrying, and says where the files are if the queue gives up.
type FilesLeftError struct {
	Path string
	Err  error
}

func (e *FilesLeftError) Error() string {
	return fmt.Sprintf("The torrent was removed, but its files were left at %s: %s", e.Path, faultText(e.Err))
}

func (e *FilesLeftError) UserText() string { return e.Error() }
func (e *FilesLeftError) Unwrap() error    { return e.Err }

// GiveUpMessage is what the queue shows when it stops retrying a timeout.
func (e *FilesLeftError) GiveUpMessage() string {
	return fmt.Sprintf("The torrent was removed, but rtorrent didn't answer when asked to delete its files, so they are still at %s.", e.Path)
}

func faultText(err error) string {
	var f *xmlrpc.Fault
	if errors.As(err, &f) {
		return f.Message
	}
	return err.Error()
}

// quote shortens text before it goes into a message.
func quote(s string) string {
	if len(s) > 60 {
		s = s[:60] + "..."
	}
	return fmt.Sprintf("%q", s)
}

// Remove stops and erases a torrent and, with withData, deletes its files. It
// plans and runs the removal at once; see PlanRemove for a removal that is
// accepted now and runs later.
func (c *Client) Remove(ctx context.Context, hash string, withData bool) error {
	t := client.Torrent{Hash: hash}
	var all []client.Torrent
	if withData {
		var ok bool
		if all, ok = c.listed(); !ok {
			return &RefusedError{Msg: StartingMessage}
		}
		found := false
		for _, x := range all {
			if x.Hash == hash {
				t, found = x, true
				break
			}
		}
		if !found {
			return client.ErrNotFound
		}
	}
	p, err := c.PlanRemove(t, withData, all)
	if err != nil {
		return err
	}
	return p.Run(ctx)
}

var _ client.RemovePlanner = (*Client)(nil)

// removePlan is one accepted removal. Run may be called again after a failure
// that was a timeout: every step accepts having been done already.
type removePlan struct {
	onErased func()

	c        *Client
	t        client.Torrent
	withData bool
	files    string
	// How far earlier runs got.
	checked, eraseTried bool
	fresh               []client.Torrent // the list the recheck read in this run
}

// OnErased sets what runs once rtorrent no longer has the torrent, before its
// files are deleted.
func (p *removePlan) OnErased(fn func()) { p.onErased = fn }

// PlanRemove accepts a removal. With withData the files' path is the one in t
// now, checked now against every other torrent in all: an unsafe one is
// refused before anything is done. When Run starts, before it changes
// anything, it reads the list again and checks the path afresh: a move queued
// ahead of it may have put the files elsewhere, and then nothing is removed.
// The sharing check runs once more just before the delete.
func (c *Client) PlanRemove(t client.Torrent, withData bool, all []client.Torrent) (client.RemovePlan, error) {
	p := &removePlan{c: c, t: t, withData: withData}
	if withData {
		files, err := c.checkDataPath(t, all)
		if err != nil {
			return nil, err
		}
		p.files = files
	}
	return p, nil
}

// Run does the removal.
func (p *removePlan) Run(ctx context.Context) error {
	c, t := p.c, p.t
	p.fresh = nil
	if p.withData {
		// Without a way to list the torrents there is no way to tell whether
		// the folder is shared, so nothing is touched.
		if _, ok := c.listed(); !ok {
			return &RefusedError{Msg: StartingMessage}
		}
	}
	if p.withData && !p.checked {
		if err := p.recheck(ctx); err != nil {
			return err
		}
		p.checked = true
	}
	if err := c.Stop(ctx, t.Hash); err != nil {
		if !IsNoSuchTorrent(err) {
			return err
		}
		if p.withData && !p.eraseTried {
			return &KeptError{Msg: fmt.Sprintf("%s was no longer in rtorrent, so Agos deleted nothing. Its files may still be at %s.", quote(t.Name), p.files)}
		}
	}
	p.eraseTried = true
	if err := c.Erase(ctx, t.Hash); err != nil && !IsNoSuchTorrent(err) {
		return err
	}
	if p.onErased != nil {
		p.onErased()
	}
	if p.withData {
		// The list may have changed since the request was accepted.
		// A list read in this run is fresher than the lister's.
		all := p.fresh
		if all == nil {
			var ok bool
			if all, ok = c.listed(); !ok {
				return &FilesLeftError{Path: p.files, Err: errors.New("Agos can't tell which torrents share this folder")}
			}
		}
		if client.SharedFolder(p.files, t.Hash, all) {
			return &FilesLeftError{Path: p.files, Err: errors.New(sharedMessage)}
		}
		if err := c.RemoveTree(ctx, p.files); err != nil {
			return &FilesLeftError{Path: p.files, Err: err}
		}
	}
	return nil
}

// checkDataPath returns the cleaned path to delete for a torrent, or says why
// Agos won't. It must wait until the default download folder is protected; the
// path must be absolute, must not be a protected path, must lie strictly
// inside the folder the torrent was saved in, and must not be shared with any
// other torrent.
func (c *Client) checkDataPath(t client.Torrent, all []client.Torrent) (string, error) {
	refuse := func(why string) (string, error) {
		return "", &RefusedError{Msg: fmt.Sprintf("Agos won't delete the files of %s: %s.", quote(t.Name), why)}
	}
	if !c.DefaultProtected() {
		// main protects the default folder as soon as rtorrent names it; until
		// then a torrent saved in that folder could not be told apart. The
		// mover's folders are protected earlier, so the list being non-empty
		// says nothing about this.
		return "", &RefusedError{Msg: StartingMessage}
	}
	switch {
	case t.DataPath() == "":
		return refuse("rtorrent doesn't say where they are")
	case !path.IsAbs(t.DataPath()):
		return refuse("their location isn't a full path")
	}
	// The mover's rule too: the path must be named after the torrent, in the
	// folder it was saved in. Otherwise it may be a folder of other files.
	files, err := t.OwnDataPath()
	switch {
	case errors.Is(err, client.ErrNotNamed):
		p := path.Clean(t.DataPath())
		return "", &RefusedError{Msg: fmt.Sprintf("Agos won't delete the files of %s: rtorrent says they are %s, which isn't named after the torrent, so it may hold other files. Nothing was removed; the files are still at %s.", quote(t.Name), p, p)}
	case err != nil:
		return refuse("they are not inside the folder it was saved in")
	}
	for _, p := range c.Protected() {
		if files == p {
			return refuse("that location is a folder Agos never deletes")
		}
	}
	if parent := path.Dir(files); parent == "/" {
		return refuse("the folder it was saved in is unknown")
	}
	if client.SharedFolder(files, t.Hash, all) {
		return "", &RefusedError{Msg: sharedMessage}
	}
	return files, nil
}

// recheck runs as a removal with data starts, before anything is changed.
// Actions queued ahead of it (a move of the same torrent) may have changed
// where its files are, so it reads rtorrent's list again and checks the path
// the request accepted against the path now. Any difference, or a path no
// longer safe, stops the removal with the torrent kept and nothing deleted. A
// torrent no longer listed is left to the stop, which tells.
func (p *removePlan) recheck(ctx context.Context) error {
	t := p.t
	list, err := p.c.List(ctx)
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	if err != nil {
		return &KeptError{Err: scgi.ErrTimeout, Msg: fmt.Sprintf("rtorrent didn't answer when Agos checked where the files of %s are, so nothing was removed. They were at %s.", quote(t.Name), p.files)}
	}
	p.fresh = list
	var cur client.Torrent
	found := false
	for _, x := range list {
		if x.Hash == t.Hash {
			cur, found = x, true
			break
		}
	}
	if !found {
		return nil
	}
	now, err := p.c.checkDataPath(cur, list)
	if err != nil {
		return &KeptError{Msg: err.Error() + " The torrent wasn't removed."}
	}
	if now != p.files {
		return &KeptError{Msg: fmt.Sprintf("The files of %s moved to %s after you asked to remove them, so Agos deleted nothing and kept the torrent. Ask again to remove it with its files.", quote(t.Name), now)}
	}
	return nil
}
