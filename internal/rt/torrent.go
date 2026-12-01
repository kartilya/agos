// Package rt is the typed client for rtorrent.
package rt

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
	ErrNoDataPath = errors.New("rt: the data's location is unknown")
	// ErrNotNamed: the data path's last part is not exactly the torrent's name.
	ErrNotNamed = errors.New("rt: the data's location isn't named after the torrent")
	// ErrMisplaced: the data path is not in the folder the torrent was saved in.
	ErrMisplaced = errors.New("rt: the data isn't in the torrent's folder")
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

// DeriveStatus works out the status from rtorrent's flags; first match wins.
func DeriveStatus(t Torrent) Status {
	switch {
	case t.Hashing:
		return StatusChecking
	case t.Message != "" && !transientMessage(t.Message):
		return StatusError
	case t.Active && !t.Complete:
		return StatusDownloading
	case t.Active && t.Complete:
		return StatusSeeding
	}
	return StatusStopped
}

// transientMessages are the starts of tracker messages that say the tracker
// could not be reached, which is not a fault of the torrent. The first two are
// libcurl's own wording for a timeout and a failed lookup; the others were
// seen from rtorrent 0.15.5 and 0.16.28 against a tracker that refused the
// connection ("Tracker: [Couldn't connect to server]"; 0.16 adds "v4 : ").
var transientMessages = []string{"Timeout", "Could not resolve", "Couldn't resolve", "Couldn't connect"}

// transientMessage reports whether msg only says a tracker was unreachable.
func transientMessage(msg string) bool {
	rest, ok := strings.CutPrefix(msg, "Tracker: [")
	if !ok {
		return false
	}
	rest = strings.TrimPrefix(strings.TrimPrefix(rest, "v4 : "), "v6 : ")
	for _, p := range transientMessages {
		if strings.HasPrefix(rest, p) {
			return true
		}
	}
	return false
}
