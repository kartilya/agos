// Package client holds the torrent model every backend fills in, and the
// rules about where a torrent keeps its data.
package client

import (
	"errors"
	"path"
	"strings"
)

// Status is what a torrent is doing, in words the interface uses.
type Status string

const (
	StatusDownloading Status = "downloading"
	StatusSeeding     Status = "seeding"
	StatusStopped     Status = "stopped"
	StatusChecking    Status = "checking"
	StatusError       Status = "error"
	StatusMoving      Status = "moving" // set by the mover, never derived
)

// Torrent is one torrent as rtorrent reports it.
type Torrent struct {
	Hash     string  `json:"hash"`
	Name     string  `json:"name"`
	Label    string  `json:"label"`
	Dir      string  `json:"dir"`
	BasePath string  `json:"basePath"`
	Message  string  `json:"message"`
	Size     int64   `json:"size"`
	Done     int64   `json:"done"`
	UpTotal  int64   `json:"upTotal"`
	UpRate   int64   `json:"upRate"`
	DownRate int64   `json:"downRate"`
	Ratio    float64 `json:"ratio"`
	Added    int64   `json:"added"`
	Finished int64   `json:"finished"`
	Peers    int     `json:"peers"`
	// Seeds is how many of the connected peers have the whole torrent.
	Seeds    int    `json:"seeds"`
	Multi    bool   `json:"multi"`
	Complete bool   `json:"complete"`
	Active   bool   `json:"active"`
	Hashing  bool   `json:"hashing"`
	AppAdded bool   `json:"appAdded"`
	Status   Status `json:"status"`
	// Tracker is the host name of the torrent's tracker, never its address:
	// the address can hold a passkey. rtorrent's list does not carry it; the
	// store fills it in (state.Store.RunTrackers), and it is "" until then
	// and for a torrent with no tracker.
	Tracker string `json:"tracker"`
	// LastActive is when Agos last saw the torrent moving data (a non-zero
	// speed at a poll), or when it finished if that is later; 0 if neither.
	// rtorrent keeps no such time; the store fills it in.
	LastActive int64 `json:"lastActive"`
}

// ParentDir is the folder the torrent's data sits in. For a multi-file
// torrent Dir is the torrent's own folder; for a single file it is already
// the containing folder. Paths are the server's, so they use forward slashes.
func (t Torrent) ParentDir() string {
	if t.Multi && t.Dir != "" {
		return path.Dir(path.Clean(t.Dir)) // "/d/S/" sits in /d, as "/d/S" does
	}
	return t.Dir
}

// Why OwnDataPath refused.
var (
	// ErrNoDataPath: rtorrent doesn't give a full path for the data.
	ErrNoDataPath = errors.New("client: the data's location is unknown")
	// ErrNotNamed: the data path's last part is not exactly the torrent's name.
	ErrNotNamed = errors.New("client: the data's location isn't named after the torrent")
	// ErrMisplaced: the data path is not in the folder the torrent was saved in.
	ErrMisplaced = errors.New("client: the data isn't in the torrent's folder")
)

// OwnDataPath is DataPath, cleaned, when it can only be this torrent's own
// data: a full path whose last part is exactly the torrent's name (for a
// single file, the file itself), sitting in the folder the torrent was saved
// in. A multi-file torrent added without its name in the path, or repointed
// with d.directory_base.set at an existing folder such as /data/Movies, has
// that folder as its data path, and the folder may hold other files.
//
// Removing data and moving data both use this one rule, so they can't drift.
func (t Torrent) OwnDataPath() (string, error) {
	p := t.DataPath()
	if !path.IsAbs(p) || strings.ContainsRune(p, 0) {
		return "", ErrNoDataPath
	}
	p = path.Clean(p)
	if p == "/" {
		return "", ErrNoDataPath
	}
	name := path.Base(p)
	if name != t.Name {
		return "", ErrNotNamed
	}
	if name == "." || name == ".." || path.Clean(t.ParentDir()) != path.Dir(p) {
		return "", ErrMisplaced
	}
	return p, nil
}

// DataPath is where the torrent's files are. d.base_path is empty for a
// download that was never opened, and a closed one keeps the value from its
// last open: it stays stale after d.directory.set until the next start (seen
// on 0.15.5 and 0.16.28). So base_path is used while the download is active
// or agrees with d.directory, and otherwise the path is derived from what is always known:
// the directory, the name and whether the torrent has many files. A
// multi-file torrent's directory is its own folder; a single file sits in the
// directory under its name. It is "" only when none of that is known.
func (t Torrent) DataPath() string {
	if t.BasePath != "" {
		base := path.Clean(t.BasePath)
		// An active download's base_path is live; only a closed one goes stale.
		if t.Active || t.agreesWithDir(base) {
			return base
		}
	}
	if p := DataPathFrom(t.Dir, t.Name, t.Multi); p != "" {
		return p
	}
	if t.BasePath != "" {
		return path.Clean(t.BasePath)
	}
	return ""
}

// agreesWithDir reports whether base could be this torrent's data given its
// directory: the directory itself for many files, a path inside it for one.
func (t Torrent) agreesWithDir(base string) bool {
	if t.Dir == "" {
		return true
	}
	if t.Multi {
		return base == path.Clean(t.Dir)
	}
	return path.Dir(base) == path.Clean(t.Dir)
}

// DataPathFrom derives the data location from d.directory, the torrent's name
// and whether it has many files. It returns "" if the directory or (for a
// single file) the name is missing.
func DataPathFrom(dir, name string, multi bool) string {
	if dir == "" {
		return ""
	}
	if multi {
		return path.Clean(dir)
	}
	if name == "" {
		return ""
	}
	return path.Join(dir, name)
}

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

// File priorities, as rtorrent numbers them.
const (
	PrioritySkip   = 0
	PriorityNormal = 1
	PriorityHigh   = 2
)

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

// CheckState is where a torrent's hash check stands.
type CheckState struct {
	// Queued: the client means to check it.
	Queued bool
	// Running: the check is reading the data now.
	Running bool
	// Hashed is how many pieces the check has read so far.
	Hashed int64
	// Started: the torrent is meant to be running.
	Started bool
}
