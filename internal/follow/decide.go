package follow

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

// Zone is the zone a waiting reason's clock time is shown in.
var Zone = time.Local

// Item is a feed item the decision looks at. Published is the feed's own date
// for it, 0 when the feed gave none.
type Item struct {
	ID          int64
	Title, Link string
	Seen        int64
	Published   int64
	R           release.Release
}

// listed is when the item came out: the feed's date for it, never later than
// when Agos first saw it. A feed's first poll stores its whole backlog at
// once; the date says that backlog is not new, and an undated item of that
// poll (Published db.Backlog) came out before any starting point.
func (it Item) listed() int64 {
	if it.Published == db.Backlog {
		return 0
	}
	if it.Published > 0 && it.Published < it.Seen {
		return it.Published
	}
	return it.Seen
}

// Had is a copy already held, from the grab table, whatever added it.
type Had struct {
	Episode, Link, Hash string
	At                  int64
}

// Decision is what to do with one item, and why, in a sentence for the user.
type Decision struct {
	ItemID int64
	Do     string // "grab" | "wait" | "skip" | "had"
	Reason string
	Until  int64 // for "wait": when the window closes
}

// Best is the highest resolution and HDR type remembered for a series. In the
// map Decide takes, Episode is the episode that reached it and Other the best
// of every other episode, so an episode is never its own history.
type Best struct {
	Resolution, HDR string
	Episode         string
	Other           *Best
}

// ForEpisode is what the series' other episodes say: the best itself, or the
// best of the rest when ep is the episode that reached it.
func (b Best) ForEpisode(ep string) Best {
	if b.Episode == "" || b.Episode != ep {
		return Best{Resolution: b.Resolution, HDR: b.HDR}
	}
	if b.Other == nil {
		return Best{}
	}
	return Best{Resolution: b.Other.Resolution, HDR: b.Other.HDR}
}

var resOrder = map[string]int{"2160p": 4, "1080p": 3, "720p": 2, "480p": 1}
var hdrOrder = map[string]int{"DV.HDR": 3, "HDR": 2, "DV": 1}

// UsualFor is the usual form for episode ep of a series, as Decide sees it:
// learned from the series' other episodes, limited to the show's Quality.
// It is empty when no other episode has been listed.
func UsualFor(s Show, b Best, ep string) Best { return Usual(s, b.ForEpisode(ep)) }

// Usual limits b to the show's Quality: when b's resolution is not allowed, the
// highest allowed resolution with an unknown HDR. Nothing remembered stays so.
func Usual(s Show, b Best) Best {
	if b.Resolution == "" || s.resolutionAllowed(b.Resolution) {
		return b
	}
	top := ""
	for _, q := range s.Quality {
		if resOrder[q] > resOrder[top] {
			top = q
		}
	}
	return Best{Resolution: top}
}

func describeBest(b Best) string {
	if b.HDR == "" || b.HDR == "SDR" {
		return b.Resolution
	}
	return b.Resolution + " " + b.HDR
}

// noun is what one copy is a copy of, in a reason: "episode" or "release".
func noun(kind string) string {
	if kind == "episode" {
		return "episode"
	}
	return "release"
}

// ofThis is " of this release" for anything that is not an episode, "" for an
// episode, whose reasons stay as they were.
func ofThis(kind string) string {
	if kind == "episode" {
		return ""
	}
	return " of this release"
}

// rank orders copies of one unit. Releases that are neither episodes nor
// films carry no quality worth comparing: all their copies rank equal, so the
// first listed wins.
func rank(s Show, r release.Release) int {
	if s.kindOf(r) == "other" {
		return 0
	}
	return release.Rank(r, s.Extras)
}

// currentSeasons picks "this season" from how many copies each season has
// listed: the highest. A title is whatever its uploader typed, so one listing
// that jumps more than a season ahead ("S99E01" beside season 2, or a typo)
// does not close the season below it; that one stays current too.
func currentSeasons(counts map[int]int) map[int]bool {
	order := slices.Sorted(maps.Keys(counts))
	slices.Reverse(order)
	cur := map[int]bool{}
	for i, n := range order {
		cur[n] = true
		if counts[n] > 1 || i+1 == len(order) || n-order[i+1] <= 1 {
			break
		}
	}
	return cur
}

// Decide decides every item whose series the show follows, in item order. It is
// pure: the same inputs give the same decisions. best is keyed by Release.Key.
// Each item is decided with the other copies of its unit (Release.Unit): an
// episode, a film, or one release of anything else.
func Decide(s Show, items []Item, had []Had, best map[string]Best, now int64) []Decision {
	hadLink := map[string]bool{}
	hadEp := map[string][]Had{}
	for _, h := range had {
		if h.Link != "" {
			hadLink[h.Link] = true
		}
		if h.Episode != "" {
			hadEp[h.Episode] = append(hadEp[h.Episode], h)
		}
	}
	// With the best or the first copy, a season pack trumps that season's
	// loose episodes: a held pack holds every episode of its season, and a
	// pack open in this pass is taken instead of its season's episodes. Held
	// episodes do not keep a pack away; nothing already held is removed.
	single := s.copies() != "every"
	// The seasons that count as "this season" per series, for a show that
	// starts at this season: the highest one listed in a quality the show takes.
	current := map[string]map[int]bool{}
	if s.from() == "season" {
		seasons := map[string]map[int]int{} // series -> season -> copies listed
		for _, it := range items {
			if !s.Matches(it.R.Key) || s.kindOf(it.R) != "episode" || !s.resolutionAllowed(it.R.Resolution) {
				continue
			}
			if seasons[it.R.Key] == nil {
				seasons[it.R.Key] = map[int]int{}
			}
			seasons[it.R.Key][it.R.Season]++
		}
		for key, counts := range seasons {
			current[key] = currentSeasons(counts)
		}
	}

	var out []Decision
	index := map[int64]int{} // item ID -> position in out
	set := func(id int64, do, reason string, until int64) {
		out[index[id]] = Decision{ItemID: id, Do: do, Reason: reason, Until: until}
	}
	groups := map[string][]Item{}
	var order []string
	for _, it := range items {
		if !s.Matches(it.R.Key) {
			continue
		}
		index[it.ID] = len(out)
		d := Decision{ItemID: it.ID, Do: "skip"}
		ep := s.UnitOf(it.R)
		kind := s.kindOf(it.R)
		episode := kind == "episode"
		switch {
		case ep == "" && !s.any():
			d.Reason = "Not an episode"
		case ep == "":
			d.Reason = "Not a release"
		case kind != "other" && !s.resolutionAllowed(it.R.Resolution):
			if it.R.Resolution == "" {
				d.Reason = "Unknown quality is switched off"
			} else {
				d.Reason = it.R.Resolution + " is switched off"
			}
		// "This season" means nothing to a release that is not an episode:
		// it starts, as "next" does, when the follow was turned on.
		case (s.from() == "next" || s.from() == "season" && !episode) && it.listed() < s.Since,
			s.from() == "season" && episode && !current[it.R.Key][it.R.Season]:
			d.Reason = "Before your starting point"
		case hadLink[it.Link] && it.Link != "":
			d.Do, d.Reason = "had", "Already grabbed"
		case single && !it.R.Pack && len(hadEp[seasonOf(ep)]) > 0:
			d.Reason = "You already have this season's pack"
		default:
			d.Do = "" // open: decided with its episode's other copies
			if _, ok := groups[ep]; !ok {
				order = append(order, ep)
			}
			groups[ep] = append(groups[ep], it)
		}
		out = append(out, d)
	}

	// Within one pass the pack wins: an episode whose season has a pack open
	// here is skipped, as the pack (taken now or when its window closes)
	// holds it.
	if single {
		openPack := map[string]bool{}
		for _, ep := range order {
			if groups[ep][0].R.Pack {
				openPack[ep] = true
			}
		}
		kept := order[:0]
		for _, ep := range order {
			if sk := seasonOf(ep); sk != "" && openPack[sk] {
				for _, it := range groups[ep] {
					set(it.ID, "skip", "The season pack is being taken instead", 0)
				}
				continue
			}
			kept = append(kept, ep)
		}
		order = kept
	}

	byLink := map[string]Item{}
	for _, it := range items {
		byLink[it.Link] = it
	}
	for _, ep := range order {
		g := groups[ep]
		sort.SliceStable(g, func(i, j int) bool {
			ri, rj := rank(s, g[i].R), rank(s, g[j].R)
			if ri != rj {
				return ri > rj
			}
			if g[i].Seen != g[j].Seen {
				return g[i].Seen < g[j].Seen
			}
			return g[i].ID < g[j].ID
		})
		top := g[0]
		earliest := g[0]
		for _, it := range g {
			if it.Seen < earliest.Seen {
				earliest = it
			}
		}
		rest := func(reason func(Item) string) {
			for _, it := range g {
				if it.ID != top.ID {
					set(it.ID, "skip", reason(it), 0)
				}
			}
		}

		if s.copies() == "every" {
			for _, it := range g {
				set(it.ID, "grab", "You asked for every copy", 0)
			}
			continue
		}

		if held := hadEp[ep]; len(held) > 0 {
			var mine []release.Release // held copies we can see among the items
			bestHeld := -1
			for _, h := range held {
				if it, ok := byLink[h.Link]; ok && h.Link != "" {
					mine = append(mine, it.R)
					if r := rank(s, it.R); r > bestHeld {
						bestHeld = r
					}
				}
			}
			taken := false
			for _, it := range g {
				better := s.Later == "also" && len(mine) > 0
				for _, m := range mine {
					if !release.RealStepUp(m, it.R) {
						better = false
					}
				}
				switch {
				case better && !taken:
					taken = true
					set(it.ID, "grab", "A better copy than the one you have", 0)
				case better:
					set(it.ID, "skip", "Another copy was taken first", 0)
				case it.R.Pack:
					set(it.ID, "skip", "You already have this season's pack", 0)
				case s.kindOf(it.R) == "episode" && bestHeld >= rank(s, it.R),
					s.kindOf(it.R) != "episode" && bestHeld > rank(s, it.R):
					set(it.ID, "skip", "A better copy"+ofThis(s.kindOf(it.R))+" was already here", 0)
				default:
					set(it.ID, "skip", "You already have this "+noun(s.kindOf(it.R)), 0)
				}
			}
			continue
		}

		n := len(g)
		only := func(otherwise string) string {
			if n == 1 {
				return "The only copy"
			}
			return otherwise
		}
		if s.copies() == "first" || s.kindOf(g[0].R) == "other" {
			// The copies of a release with nothing to rank are equal, so
			// there is no better one to wait for: the first listed is taken.
			first := earliest
			set(first.ID, "grab", only("The first copy"), 0)
			for _, it := range g {
				if it.ID != first.ID {
					set(it.ID, "skip", "Another copy was taken first", 0)
				}
			}
			continue
		}
		if s.Wait == 0 {
			set(top.ID, "grab", only(fmt.Sprintf("Best of %d", n)), 0)
			rest(func(it Item) string { return "A better copy" + ofThis(s.kindOf(it.R)) + " was listed" })
			continue
		}

		// Best copy, with a wait: the window opens when the first copy was seen.
		closes := earliest.Seen + int64(s.Wait)
		later := func(it Item) string {
			if top.Seen > it.Seen {
				return "A better copy" + ofThis(s.kindOf(it.R)) + " came " + span(top.Seen-it.Seen) + " later"
			}
			return "A better copy" + ofThis(s.kindOf(it.R)) + " was already listed"
		}
		if now >= closes {
			set(top.ID, "grab", only(fmt.Sprintf("Best of %d", n)), 0)
			rest(later)
			continue
		}
		// The usual form is learned from the series' other episodes only: the
		// copies of this one are what is being decided. Nothing that is not an
		// episode learns one: a film's series key may be a show's or another
		// film's.
		target, remembered := Best{}, false
		if s.kindOf(top.R) == "episode" {
			target = UsualFor(s, best[top.R.Key], ep)
		}
		if target.Resolution != "" {
			remembered = true
		} else {
			target = Best{Resolution: highestAllowed(s), HDR: "DV.HDR"}
		}
		got := Best{Resolution: top.R.Resolution, HDR: top.R.HDR}
		if !target.Higher(got) {
			reason := "The usual best copy (" + describeBest(target) + ")"
			if got.Higher(target) {
				reason = "Better than the usual best copy (" + describeBest(target) + ")"
			}
			if !remembered {
				reason = "It cannot be bettered (" + describeBest(target) + ")"
			}
			set(top.ID, "grab", reason, 0)
			rest(later)
			continue
		}
		until := time.Unix(closes, 0).In(Zone).Format("3:04 pm")
		// Name a form only when the series' other episodes came in it; with no
		// such history, say plainly what the wait is for.
		reason := "Waiting until " + until + " in case a better copy is listed"
		if remembered {
			reason = "Waiting for the " + describeBest(target) + " copy until " + until
		}
		for _, it := range g {
			set(it.ID, "wait", reason, closes)
		}
	}
	return out
}

// seasonOf is the season key of an episode key: "key|s02" for "key|s02e05".
// It is "" for a pack, a dated episode or anything else.
func seasonOf(ep string) string {
	i := strings.LastIndexByte(ep, '|')
	if i < 0 {
		return ""
	}
	rest := ep[i+1:]
	e := strings.IndexByte(rest, 'e')
	if len(rest) < 2 || rest[0] != 's' || e < 2 {
		return ""
	}
	return ep[:i+1] + rest[:e]
}

// highestAllowed is the best resolution the show allows: 2160p when it allows
// anything.
func highestAllowed(s Show) string {
	top := "2160p"
	if len(s.Quality) > 0 {
		top = ""
		for _, q := range s.Quality {
			if resOrder[q] > resOrder[top] {
				top = q
			}
		}
	}
	return top
}

// span words a gap in seconds as minutes, or hours from 60 minutes on.
func span(seconds int64) string {
	m := (seconds + 30) / 60
	if m < 1 {
		m = 1
	}
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	h := (m + 30) / 60
	if h == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%d hours", h)
}
