package follow

import (
	"strings"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

// ItemWindow and BestWindow are how far back the engine looks at feed items
// and at remembered best copies.
const (
	ItemWindow = itemWindow
	BestWindow = bestWindow
)

// Inputs is what Decide needs for one show, built from rows loaded once.
type Inputs struct {
	Items      []Item
	FeedOf     map[int64]int64 // item ID -> feed ID
	Had        []Had
	FailedItem map[int64]bool
	FailedEp   map[string]bool
	Retry      map[int64]db.Grab
}

// Series is every distinct series key on the stored feed items, with the feeds
// it appears on, read once per tick or request. A show picks its series from
// it with Matches, so only the items of those series are ever loaded.
type Series struct {
	keys    []string // sorted
	feedsOf map[string][]int64
}

// LoadSeries reads the distinct series keys with one query.
func LoadSeries(d *db.DB) (*Series, error) {
	pairs, err := d.SeriesKeys()
	if err != nil {
		return nil, err
	}
	sr := &Series{feedsOf: map[string][]int64{}}
	for _, p := range pairs { // sorted by key
		if len(sr.keys) == 0 || sr.keys[len(sr.keys)-1] != p.Key {
			sr.keys = append(sr.keys, p.Key)
		}
		sr.feedsOf[p.Key] = append(sr.feedsOf[p.Key], p.FeedID)
	}
	return sr, nil
}

// Matching returns the series keys s follows that appear on its feeds.
func (sr *Series) Matching(s Show) []string {
	var out []string
	matches := s.matcher()
	for _, k := range sr.keys {
		if !matches(k) {
			continue
		}
		if len(s.Feeds) == 0 || sharesFeed(s.Feeds, sr.feedsOf[k]) {
			out = append(out, k)
		}
	}
	return out
}

func sharesFeed(want, have []int64) bool {
	for _, w := range want {
		for _, h := range have {
			if w == h {
				return true
			}
		}
	}
	return false
}

// Items loads the items of the series s follows on its feeds, first seen at or
// after since, oldest first, and says how many series that is.
func (sr *Series) Items(d *db.DB, s Show, since int64) (items []db.FeedItem, series int, err error) {
	keys := sr.Matching(s)
	if len(keys) == 0 {
		return nil, 0, nil
	}
	items, err = d.FeedItemsByKeys(keys, s.Feeds, since)
	return items, len(keys), err
}

// BuildInputs is the one place a show's items and held copies are worked out,
// for the engine and for the preview. stored is any set of feed items (the
// show's feeds are picked out here, and items older than ItemWindow dropped);
// grabs is every grab; showID is 0 for a show not yet saved.
func BuildInputs(s Show, showID int64, stored []db.FeedItem, grabs []db.Grab, now int64) Inputs {
	in := Inputs{FeedOf: map[int64]int64{}, FailedItem: map[int64]bool{}, FailedEp: map[string]bool{}, Retry: map[int64]db.Grab{}}
	feeds := map[int64]bool{}
	for _, id := range s.Feeds {
		feeds[id] = true
	}
	links := map[string]bool{}
	epOfLink := map[string]string{} // over every stored item, for imported history
	for _, fi := range stored {
		if fi.Link != "" && fi.Episode != "" && (s.any() || release.IsEpisodeUnit(fi.Episode)) {
			epOfLink[fi.Link] = fi.Episode
		}
		if fi.Seen < now-ItemWindow || (len(feeds) > 0 && !feeds[fi.FeedID]) || !s.Matches(fi.Key) {
			continue
		}
		in.Items = append(in.Items, Item{ID: fi.ID, Title: fi.Title, Link: fi.Link, Seen: fi.Seen, Published: fi.Published, R: release.Parse(fi.Title)})
		in.FeedOf[fi.ID] = fi.FeedID
		links[fi.Link] = true
	}
	isPack := map[int64]bool{}
	for _, it := range in.Items {
		isPack[it.ID] = it.R.Pack
	}
	dead := map[int64]bool{}      // items never to be tried again
	deadLink := map[string]bool{} // and their links: a listing pruned and seen again has a new ID
	for _, g := range grabs {
		mine := showID != 0 && g.ShowID == showID
		// The unit stored on the row was worked out by the parser of its
		// day; the title says what it is now.
		if g.Title != "" {
			g.Episode = s.UnitOf(release.Parse(g.Title))
		}
		switch {
		case mine && g.State == "grabbed":
			in.Had = append(in.Had, Had{Episode: g.Episode, Link: g.Link, Hash: g.Hash, At: g.At})
		case g.Outside() && g.State == "grabbed":
			// ruTorrent's history, or a torrent picked from a feed by hand, holds
			// an episode when the row names it (the import found the torrent still
			// in rtorrent; a picked one has its title) or its link is a stored item.
			ep := g.Episode
			if ep == "" {
				ep = epOfLink[g.Link]
			}
			if (ep != "" && s.Matches(seriesOf(ep))) || (g.Link != "" && links[g.Link]) {
				in.Had = append(in.Had, Had{Episode: ep, Link: g.Link, Hash: g.Hash, At: g.At})
			}
		case mine && g.State == "dismissed":
			// A failed copy the user let go is as good as absent: it is never
			// tried again, and another copy of its episode may be taken.
			dead[g.ItemID] = true
			if g.Link != "" {
				deadLink[g.Link] = true
			}
		case mine && g.State == "failed" && (isPack[g.ItemID] || release.Parse(g.Title).Pack):
			// A season pack given up on is as good as absent: its season's
			// episodes are decided without it, and another pack may be taken.
			dead[g.ItemID] = true
		case mine && g.State == "failed":
			in.FailedItem[g.ItemID] = true
			if g.Episode != "" {
				in.FailedEp[g.Episode] = true
			}
		case mine && g.State == "retry":
			in.Retry[g.ItemID] = g
		}
	}
	if len(dead) > 0 {
		kept := in.Items[:0]
		for _, it := range in.Items {
			if !dead[it.ID] && !deadLink[it.Link] {
				kept = append(kept, it)
			}
		}
		in.Items = kept
	}
	return in
}

// seriesOf is the series key of an episode key ("key|s01e02").
func seriesOf(ep string) string {
	if i := strings.LastIndexByte(ep, '|'); i >= 0 {
		return ep[:i]
	}
	return ep
}

// BestMap converts remembered bests to what Decide takes.
func BestMap(m map[string]db.SeriesBest) map[string]Best {
	out := make(map[string]Best, len(m))
	for k, b := range m {
		out[k] = Best{Resolution: b.Resolution, HDR: b.HDR, Episode: b.Episode}
		if b.OtherResolution != "" {
			out[k] = Best{Resolution: b.Resolution, HDR: b.HDR, Episode: b.Episode,
				Other: &Best{Resolution: b.OtherResolution, HDR: b.OtherHDR}}
		}
	}
	return out
}

// Words says a best copy as words: "2160p DV.HDR", "1080p", "" for none.
func (b Best) Words() string {
	if b.Resolution == "" {
		return ""
	}
	return describeBest(b)
}

// Higher reports whether b outranks o (resolution first, then HDR).
func (b Best) Higher(o Best) bool {
	if resOrder[b.Resolution] != resOrder[o.Resolution] {
		return resOrder[b.Resolution] > resOrder[o.Resolution]
	}
	return hdrOrder[b.HDR] > hdrOrder[o.HDR]
}
