// Package attention works out what is waiting for the person: the items on
// Home's "Waiting for you" list. Items is a pure function of what it is given,
// so the same state always gives the same list in the same order, and the
// event stream can tell by comparing two lists whether anything changed.
package attention

import (
	"fmt"
	"math"
	"path"
	"sort"
	"strings"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/state"
)

// Item kinds, most urgent first.
const (
	KindUnreachable = "rtorrent_unreachable"
	KindDiskLow     = "disk_low"
	KindMoveFailed  = "move_failed"
	KindError       = "torrent_error"
	KindStuck       = "check_stuck"
	KindUnfiled     = "unfiled"
	KindRule        = "rule"
	KindGrab        = "grab"
)

// Rule cards come straight after the two system-wide problems: the user made
// them on purpose, and a long list of torrent problems must not bury them. A
// failed grab is next: an episode the user asked for did not arrive.
var rank = map[string]int{KindUnreachable: 0, KindDiskLow: 1, KindRule: 2, KindGrab: 3, KindMoveFailed: 4, KindStuck: 5, KindError: 6, KindUnfiled: 7}

const (
	// UnreachableAfter is how long rtorrent must have been silent before it
	// is worth telling anyone: one slow answer is not an outage.
	UnreachableAfter = 30
	// StaleAfter is how old a disk reading may be and still count. A reading
	// older than this is shown as unknown and raises nothing, so numbers from
	// before rtorrent went quiet never cause a false alarm.
	StaleAfter = 180
)

// Item is one thing that needs the person. Since is a Unix time; for a
// torrent it is the nearest moment known (when it finished, else when it was
// added), since rtorrent does not say when an error began.
type Item struct {
	Kind    string   `json:"kind"`
	Hash    string   `json:"hash"`
	Name    string   `json:"name"`
	Reason  string   `json:"reason"`
	Since   int64    `json:"since"`
	Actions []string `json:"actions"`
	// Rule is set on a rule item only.
	Rule *RuleInfo `json:"rule,omitempty"`
	// Grab is set on a grab item only.
	Grab *GrabInfo `json:"grab,omitempty"`
	// Cover is set on an error item for a single episode only: whether
	// another torrent already holds that episode.
	Cover *CoverInfo `json:"cover,omitempty"`
}

// CoverInfo says whether another torrent holds the episode an error item's
// torrent is for. Kind is "pack" (a season pack of the same show and season),
// "episode" (another copy of the episode), "similar" (a torrent that holds the
// episode under the same name but for a year: perhaps the same show, perhaps
// a remake, so it is offered to be checked) or "none" (Hash and Name empty).
// More is how many further torrents also hold it.
type CoverInfo struct {
	Kind string `json:"kind"`
	Hash string `json:"hash"`
	Name string `json:"name"`
	More int    `json:"more"`
}

// GrabInfo says which failed grab a card is about, so it can be dismissed, and
// which followed show it was for.
type GrabInfo struct {
	ID     int64  `json:"id"`
	ShowID int64  `json:"showId"`
	Show   string `json:"show"`
}

// RuleInfo is what a rule's card says about the click: which rule, what it
// does, and to how many torrents of what total size.
type RuleInfo struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Count  int    `json:"count"`
	Size   int64  `json:"size"`
	// Whole percent of the download disk in use now and after the files go.
	// Both 0 unless the action is removeData and the disk's size is known.
	DiskFrom int `json:"diskFrom"`
	DiskTo   int `json:"diskTo"`
	// Fingerprint names the action and the set of torrents counted here
	// (rules.Fingerprint). Running or snoozing the rule must send it
	// back, so a click does only what the card showed, to the list it showed.
	Fingerprint string `json:"fingerprint"`
}

// Settings are the inputs to Items that are not state.
type Settings struct {
	// ExcludeLabel hides torrents with this label from the torrent items.
	ExcludeLabel string
	// MinFreePercent raises disk_low under this much free space; 0 is off.
	MinFreePercent float64
	// MoverEnabled and DownloadDir decide what counts as unfiled: a finished
	// torrent with no label, in the download folder, while the mover is on.
	MoverEnabled bool
	DownloadDir  string
	// StartedAt is when Agos began; it dates a silence that began before the
	// first answer from rtorrent.
	StartedAt int64
	// ClientName is what the torrent client is called in a sentence; empty
	// means rtorrent.
	ClientName string
	// Packs says which episodes a season pack holds; a pack covers an error
	// only when its files are known to hold that episode. nil: packs never
	// cover.
	Packs PackFiles
}

// Items lists what needs the person, most urgent kind first and, within a
// kind, oldest first, then by name. rules are the cards the caller built
// itself (rules, failed grabs, stuck checks); each sorts by its kind.
func Items(snap state.Snapshot, problems []db.Problem, disks []Disk, s Settings, rules []Item, now int64) []Item {
	items := []Item{}
	name := s.ClientName
	if name == "" {
		name = "rtorrent"
	}

	if !snap.RtOK {
		since := snap.LastOKAt
		if since == 0 {
			since = s.StartedAt
		}
		if since > 0 && now-since >= UnreachableAfter {
			items = append(items, Item{
				Kind: KindUnreachable, Name: name,
				Reason:  name + " hasn't answered for " + quiet(now-since),
				Since:   since,
				Actions: []string{},
			})
		}
	}

	for _, d := range disks {
		if d.low(s.MinFreePercent, now) {
			since := d.LowSince
			if since == 0 {
				since = d.CheckedAt
			}
			items = append(items, Item{
				Kind: KindDiskLow, Name: d.Path,
				Reason:  fmt.Sprintf("The disk holding %s is %d%% full", d.Path, d.usedPercent()),
				Since:   since,
				Actions: []string{},
			})
		}
	}

	for _, p := range problems {
		if p.Kind != KindMoveFailed {
			continue
		}
		items = append(items, Item{
			Kind: KindMoveFailed, Hash: p.Hash, Name: p.Name, Reason: p.Reason, Since: p.Since,
			Actions: []string{"retry", "moveTo"},
		})
	}

	dir := ""
	if s.DownloadDir != "" {
		dir = path.Clean(s.DownloadDir)
	}
	for _, t := range snap.Torrents {
		if s.ExcludeLabel != "" && t.Label == s.ExcludeLabel {
			continue
		}
		if t.Status == client.StatusError {
			// A hash check reads every byte from disk. It can settle a doubt about
			// the files, but not a tracker that refuses the torrent, so it is not
			// offered there.
			actions := []string{"recheck", "remove"}
			if strings.HasPrefix(strings.TrimSpace(t.Message), "Tracker:") {
				actions = []string{"remove"}
			}
			// A client that gives no message (qBittorrent) has nothing to quote.
			reason := name + " reports an error"
			if t.Message != "" {
				reason = "Has an error: " + strings.TrimSpace(t.Message)
			}
			items = append(items, Item{
				Kind: KindError, Hash: t.Hash, Name: t.Name,
				Reason:  reason,
				Since:   t.Added,
				Actions: actions,
			})
		}
		if unfiled(t, dir, s) {
			since := t.Finished
			if since == 0 {
				since = t.Added
			}
			items = append(items, Item{
				Kind: KindUnfiled, Hash: t.Hash, Name: t.Name,
				Reason: "Finished, but has no label yet", Since: since,
				Actions: []string{"label"},
			})
		}
	}

	addCovers(items, snap.Torrents, s.Packs)
	items = append(items, rules...)

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch {
		case rank[a.Kind] != rank[b.Kind]:
			return rank[a.Kind] < rank[b.Kind]
		case a.Since != b.Since:
			return a.Since < b.Since
		case a.Name != b.Name:
			return a.Name < b.Name
		}
		return a.Hash < b.Hash
	})
	return items
}

func unfiled(t client.Torrent, dir string, s Settings) bool {
	if !s.MoverEnabled || dir == "" || !t.Complete || t.Hashing || strings.TrimSpace(t.Label) != "" {
		return false
	}
	if t.Status == client.StatusMoving || t.Status == client.StatusChecking {
		return false
	}
	return path.Clean(t.ParentDir()) == dir
}

// quiet says how long, in steps coarse enough that the text does not change
// at every poll: 10 s below a minute, then minutes, then hours.
func quiet(sec int64) string {
	switch {
	case sec < 60:
		return fmt.Sprintf("%d s", sec/10*10)
	case sec < 3600:
		return fmt.Sprintf("%d min", sec/60)
	}
	return fmt.Sprintf("%d h", sec/3600)
}

// Disk is the last reading of one disk. CheckedAt is 0 until a reading has
// succeeded.
type Disk struct {
	Path string `json:"path"`
	// Paths is every watched folder on this disk, Path first. Folders on one
	// device share a reading, so only the first is listed as a disk of its own.
	Paths     []string `json:"paths"`
	Total     int64    `json:"total"`
	Free      int64    `json:"free"`
	CheckedAt int64    `json:"checkedAt"`
	// LowSince is when the disk first read under the limit, 0 while it is not.
	LowSince int64 `json:"-"`
}

// UsedAfter is the whole percent of the disk in use now, and after freed
// bytes go. ok is false when the reading is unknown or stale.
func (d Disk) UsedAfter(freed, now int64) (from, to int, ok bool) {
	if !d.known(now) {
		return 0, 0, false
	}
	after := d
	after.Free = min(d.Total, d.Free+max(freed, 0))
	return d.usedPercent(), after.usedPercent(), true
}

func (d Disk) known(now int64) bool {
	return d.CheckedAt > 0 && d.Total > 0 && now-d.CheckedAt <= StaleAfter
}

func (d Disk) low(minFree float64, now int64) bool {
	return minFree > 0 && d.known(now) && float64(d.Free)*100 < minFree*float64(d.Total)
}

func (d Disk) usedPercent() int {
	if d.Total <= 0 {
		return 0
	}
	return int(math.Round(float64(d.Total-d.Free) / float64(d.Total) * 100))
}

// DiskView is a Disk as Home shows it. State is "ok", "low" or "unknown".
type DiskView struct {
	Disk
	UsedPercent int    `json:"usedPercent"`
	State       string `json:"state"`
}

// View describes a disk for the interface.
func View(d Disk, minFree float64, now int64) DiskView {
	v := DiskView{Disk: d, UsedPercent: d.usedPercent(), State: "ok"}
	switch {
	case !d.known(now):
		v.State = "unknown"
	case d.low(minFree, now):
		v.State = "low"
	}
	return v
}
