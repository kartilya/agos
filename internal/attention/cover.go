package attention

import (
	"strconv"
	"strings"
	"sync"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/release"
)

// Cover kinds.
const (
	CoverPack    = "pack"
	CoverEpisode = "episode"
	// CoverSimilar is a torrent that holds the episode under the same name
	// but for a year at the end ("Tide Pool" and "Tide Pool 2026"): the same
	// show named two ways, or a remake. It is offered to be checked and
	// never stands for a copy that is known to be there.
	CoverSimilar = "similar"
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
// dated lists, by a name, the keys that are that name and a year.
type coverIndex struct {
	by    map[string][]coverer
	dated map[string][]string
}

// undated splits a series key that ends in a year from that year: "tide pool
// 2026" is "tide pool". ok is false for a key with no year at its end or with
// nothing before it ("1923").
func undated(key string) (name string, ok bool) {
	i := strings.LastIndexByte(key, ' ')
	if i <= 0 || len(key)-i-1 != 4 {
		return "", false
	}
	y, err := strconv.Atoi(key[i+1:])
	if err != nil || y < 1900 || y > 2099 {
		return "", false
	}
	return key[:i], true
}

func newCoverIndex(ts []client.Torrent) coverIndex {
	idx := coverIndex{by: map[string][]coverer{}, dated: map[string][]string{}}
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
		if _, seen := idx.by[r.Key]; !seen {
			if name, ok := undated(r.Key); ok {
				idx.dated[name] = append(idx.dated[name], r.Key)
			}
		}
		idx.by[r.Key] = append(idx.by[r.Key], coverer{hash: t.Hash, name: t.Name, res: r.Resolution,
			season: r.Season, first: r.Episode, last: r.EpisodeEnd, pack: r.Pack})
	}
	return idx
}

// cover says what else holds the episode e of the torrent hash.
// A pack covers it only when packs knows its files hold that episode.
//
// With nothing under e's own series key, a torrent under the same name but
// for a year at the end is offered as CoverSimilar, held to the same proof.
// That name may be another show's, so it is never a pack or episode cover,
// and with the name under two years in the client nothing is offered.
func (idx coverIndex) cover(hash string, e release.Release, packs PackFiles) *CoverInfo {
	if best, kind, n := idx.holding(e.Key, hash, e, packs); best != nil {
		return &CoverInfo{Kind: kind, Hash: best.hash, Name: best.name, More: n - 1}
	}
	near := idx.dated[e.Key]
	if name, ok := undated(e.Key); ok {
		near = []string{name}
	}
	var best *coverer
	more := 0
	for _, key := range near {
		c, _, n := idx.holding(key, hash, e, packs)
		if c == nil {
			continue
		}
		if best != nil {
			return &CoverInfo{Kind: CoverNone}
		}
		best, more = c, n-1
	}
	if best == nil {
		return &CoverInfo{Kind: CoverNone}
	}
	return &CoverInfo{Kind: CoverSimilar, Hash: best.hash, Name: best.name, More: more}
}

// holding is the best torrent under the series key that holds e's episode
// (see better), whether it is a pack or an episode, and how many hold it.
func (idx coverIndex) holding(key, hash string, e release.Release, packs PackFiles) (best *coverer, bestKind string, n int) {
	for i := range idx.by[key] {
		c := &idx.by[key][i]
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
	return best, bestKind, n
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
	built := false
	for i := range items {
		if items[i].Kind != KindError {
			continue
		}
		e, ok := lone(items[i].Name)
		if !ok {
			continue
		}
		if !built {
			idx, built = newCoverIndex(ts), true
		}
		items[i].Cover = idx.cover(items[i].Hash, e, packs)
	}
}
