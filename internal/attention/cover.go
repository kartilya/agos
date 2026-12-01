package attention

import (
	"sync"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/release"
)

// Cover kinds.
const (
	CoverPack    = "pack"
	CoverEpisode = "episode"
	CoverNone    = "none"
)

var resOrder = map[string]int{"2160p": 4, "1080p": 3, "720p": 2, "480p": 1}

// parsed remembers what release.Parse read from a torrent name. Items runs
// after every change to the list, and names rarely change, so each is read
// once. It is emptied when it grows past maxParsed.
var parsed = struct {
	sync.Mutex
	m map[string]release.Release
}{m: map[string]release.Release{}}

const maxParsed = 50000

func parse(name string) release.Release {
	parsed.Lock()
	r, ok := parsed.m[name]
	parsed.Unlock()
	if ok {
		return r
	}
	r = release.Parse(name)
	parsed.Lock()
	if len(parsed.m) >= maxParsed {
		parsed.m = map[string]release.Release{}
	}
	parsed.m[name] = r
	parsed.Unlock()
	return r
}

// lone reads name as one episode of one season (no pack, no air date, not a
// run of episodes); ok is false otherwise.
func lone(name string) (release.Release, bool) {
	r := parse(name)
	return r, r.Key != "" && !r.Pack && r.AirDate == "" && r.Season >= 0 && r.Episode >= 0 && r.EpisodeEnd == r.Episode
}

// coverer is a torrent that may hold another's episode.
type coverer struct {
	hash, name, res     string
	season, first, last int
	pack                bool
}

// coverIndex holds, by series key, every finished torrent without an error
// and not being checked or moved that is an episode, a run of episodes or a
// whole-season pack (release.WholeSeason, read by the parser as Pack).
type coverIndex map[string][]coverer

func newCoverIndex(ts []client.Torrent) coverIndex {
	idx := coverIndex{}
	for _, t := range ts {
		// A torrent being checked or moved may not have its data in place.
		if !t.Complete || t.Hashing || t.Status == client.StatusError || t.Status == client.StatusChecking || t.Status == client.StatusMoving {
			continue
		}
		r := parse(t.Name)
		switch {
		case r.Key == "" || r.Season < 0 || r.AirDate != "":
			continue
		case !r.Pack && r.Episode < 0:
			continue
		}
		idx[r.Key] = append(idx[r.Key], coverer{hash: t.Hash, name: t.Name, res: r.Resolution,
			season: r.Season, first: r.Episode, last: r.EpisodeEnd, pack: r.Pack})
	}
	return idx
}

// cover says what else holds the episode e of the torrent hash.
// A pack covers it only when packs knows its files hold that episode.
func (idx coverIndex) cover(hash string, e release.Release, packs PackFiles) *CoverInfo {
	var best *coverer
	bestKind := ""
	n := 0
	for i := range idx[e.Key] {
		c := &idx[e.Key][i]
		if c.hash == hash || c.season != e.Season {
			continue
		}
		kind := CoverPack
		if c.pack {
			if packs == nil {
				continue
			}
			if eps, ok := packs.Episodes(c.hash); !ok || !eps[[2]int{e.Season, e.Episode}] {
				continue
			}
		} else {
			if e.Episode < c.first || e.Episode > c.last {
				continue
			}
			kind = CoverEpisode
		}
		n++
		if best == nil || better(kind, c, bestKind, best) {
			best, bestKind = c, kind
		}
	}
	if best == nil {
		return &CoverInfo{Kind: CoverNone}
	}
	return &CoverInfo{Kind: bestKind, Hash: best.hash, Name: best.name, More: n - 1}
}

// better orders covers: a pack before an episode, then the higher
// resolution, then by name and hash.
func better(kind string, c *coverer, bestKind string, best *coverer) bool {
	if kind != bestKind {
		return kind == CoverPack
	}
	if a, b := resOrder[c.res], resOrder[best.res]; a != b {
		return a > b
	}
	if c.name != best.name {
		return c.name < best.name
	}
	return c.hash < best.hash
}

// addCovers sets Cover on each error item whose torrent is one episode. The
// snapshot is read only when there is such an item, and once.
func addCovers(items []Item, ts []client.Torrent, packs PackFiles) {
	var idx coverIndex
	for i := range items {
		if items[i].Kind != KindError {
			continue
		}
		e, ok := lone(items[i].Name)
		if !ok {
			continue
		}
		if idx == nil {
			idx = newCoverIndex(ts)
		}
		items[i].Cover = idx.cover(items[i].Hash, e, packs)
	}
}
