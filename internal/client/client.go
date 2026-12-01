package client

import (
	"context"
	"errors"
)

// Kind names a backend.
type Kind string

const (
	KindRtorrent    Kind = "rtorrent"
	KindQbittorrent Kind = "qbittorrent"
)

// Capabilities says which optional features a backend has.
type Capabilities struct {
	Mover           bool `json:"mover"`
	Unstick         bool `json:"unstick"`
	RutorrentImport bool `json:"rutorrentImport"`
	Disks           bool `json:"disks"`
	TrackerToggle   bool `json:"trackerToggle"`
	TorrentFile     bool `json:"torrentFile"`
	Comment         bool `json:"comment"`
}

// AddOptions are what a caller can say when adding a torrent.
type AddOptions struct {
	Start bool
	Label string
}

var (
	ErrUnavailable   = errors.New("client: no answer") // safe to retry
	ErrNotFound      = errors.New("client: no such torrent")
	ErrSignInRefused = errors.New("client: sign-in refused") // never retried on a timer
)

// UserText is implemented by an error that carries a sentence for the person.
type UserText interface{ UserText() string }

// Client is a torrent client Agos can drive.
type Client interface {
	Kind() Kind
	Name() string // "rtorrent", "qBittorrent"
	Capabilities() Capabilities
	CheckLabel(label string) error

	List(ctx context.Context) ([]Torrent, error)
	TrackerHosts(ctx context.Context, hashes []string) (map[string]string, error)

	Start(ctx context.Context, hash string) error
	Stop(ctx context.Context, hash string) error
	Recheck(ctx context.Context, hash string) error
	Announce(ctx context.Context, hash string) error
	SetLabel(ctx context.Context, hash, label string) error
	Remove(ctx context.Context, hash string, withData bool) error

	Present(ctx context.Context, hash string) (bool, error)
	AddFile(ctx context.Context, data []byte, hash string, o AddOptions) error
	AddMagnet(ctx context.Context, uri, hash string, o AddOptions) error
	ConfirmAdded(ctx context.Context, hash, label string) (bool, error)

	Files(ctx context.Context, hash string) ([]File, error)
	Peers(ctx context.Context, hash string) ([]Peer, error)
	Trackers(ctx context.Context, hash string) ([]Tracker, error)
	Info(ctx context.Context, hash string) (Info, error)
	SetFilePriorities(ctx context.Context, hash string, indexes []int, priority int) error
	SetAllFilePriorities(ctx context.Context, hash string, priority int) error
	AddTracker(ctx context.Context, hash, url string) error
	TorrentFile(ctx context.Context, hash string) ([]byte, error)

	SpeedLimits(ctx context.Context) (downKB, upKB int64, err error)
	SetSpeedLimits(ctx context.Context, downKB, upKB int64) error
}

// The interfaces below are optional. Only rtorrent implements them today.

// FS is the filesystem and directory work the mover does through the client.
// Start, Stop and SetLabel are on Client.
type FS interface {
	Exists(ctx context.Context, p string) (bool, error)
	Device(ctx context.Context, p string) (string, error)
	MountTarget(ctx context.Context, p string) (string, error)
	Directory(ctx context.Context, hash string) (string, error)
	MkdirAll(ctx context.Context, p string) error
	RenameNoClobber(ctx context.Context, src, dst string) error
	CopyTree(ctx context.Context, src, dst, marker string) error
	RemoveTree(ctx context.Context, p string) error
	TreeStats(ctx context.Context, p string) (files int, bytes int64, err error)
	DiskUsage(ctx context.Context, p string) (total, free int64, err error)
	SetDirectory(ctx context.Context, hash, dir string) error
	DefaultDir(ctx context.Context) (string, error)
	Protect(paths ...string)
	Protected() []string
}

// OwnMarker is implemented by a client that marks the torrents Agos adds, so a
// torrent Agos sent before a restart is told apart from another program's.
type OwnMarker interface {
	Held(ctx context.Context, hash string) (present, mine bool, err error)
}

// RemovePlanner is implemented by a client whose remove-with-data has refusals
// to give before anything is queued, and state to keep across retries.
type RemovePlanner interface {
	PlanRemove(t Torrent, withData bool, all []Torrent) (RemovePlan, error)
}

// RemovePlan is one accepted remove. Run may be called again after a timeout.
// OnErased sets a function Run calls once the client no longer has the
// torrent, before its files are deleted.
type RemovePlan interface {
	Run(ctx context.Context) error
	OnErased(fn func())
}

// CheckRestarter reads and restarts a hash check.
type CheckRestarter interface {
	CheckState(ctx context.Context, hash string) (CheckState, error)
	RestartCheck(ctx context.Context, hash string) error
	Start(ctx context.Context, hash string) error
}

// Restartable reports the process id of the client's own process.
type Restartable interface {
	PID(ctx context.Context) (int64, error)
}

// DiskProber answers questions about the disks the client sees.
type DiskProber interface {
	Device(ctx context.Context, p string) (string, error)
	DiskUsage(ctx context.Context, p string) (total, free int64, err error)
}

// TrackerToggler turns a tracker on or off.
type TrackerToggler interface {
	SetTrackerEnabled(ctx context.Context, hash string, index int, on bool) error
}

// AutoManager reports whether the client files new torrents by category on
// its own, which sends a torrent's data to the category's folder.
type AutoManager interface {
	AutoManagementDefault(ctx context.Context) (bool, error)
}

// SignInRetrier signs in again on request.
type SignInRetrier interface {
	RetrySignIn(ctx context.Context) error
}
