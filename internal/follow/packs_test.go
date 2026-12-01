package follow

import (
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

// packShow follows Harbour Lights from the next release on, as an import, a
// pasted name or a new follow does, with no wait.
func packShow(mod func(*Show)) Show {
	s := Show{Match: Match{Mode: "is", Words: []string{"harbour", "lights"}}, Copies: "best",
		Wait: 0, From: "next", Later: "ignore", Since: 1000}
	if mod != nil {
		mod(&s)
	}
	return s
}

func packItems(titles ...string) []Item {
	var items []Item
	for i, ti := range titles {
		items = append(items, Item{ID: int64(i + 1), Title: ti, Link: "l" + ti, Seen: 2000, Published: 2000, R: release.Parse(ti)})
	}
	return items
}

func decisionOf(t *testing.T, ds []Decision, id int64) Decision {
	t.Helper()
	for _, d := range ds {
		if d.ItemID == id {
			return d
		}
	}
	t.Fatalf("no decision for %d in %+v", id, ds)
	return Decision{}
}

const s03 = "Harbour.Lights.S03.1080p.WEB-DL.H.264-GRP"

// A season pack listed after the follow began is a new release, with from
// "next" too, for both kinds; held episodes of its season do not keep it away.
func TestASeasonPackIsTakenWithFromNext(t *testing.T) {
	for _, kind := range []string{KindEpisodes, KindAny} {
		s := packShow(func(s *Show) { s.Kind = kind })
		d := decisionOf(t, Decide(s, packItems(s03), nil, nil, 2060), 1)
		if d.Do != "grab" {
			t.Errorf("%s: no episodes held: %+v", kind, d)
		}
		had := []Had{{Episode: "harbour lights|s03e01", Link: "x", At: 1500}}
		if d := decisionOf(t, Decide(s, packItems(s03), had, nil, 2060), 1); d.Do != "grab" {
			t.Errorf("%s: S03E01 held: %+v", kind, d)
		}
	}
}

// With a pack and loose episodes of its season open in one pass, the pack is
// taken and the episodes are not; an episode of another season still is.
func TestTheSeasonPackWinsOverItsEpisodesInOnePass(t *testing.T) {
	items := packItems(s03,
		"Harbour.Lights.S03E01.1080p.WEB-DL.H.264-GRP",
		"Harbour.Lights.S03E02.2160p.WEB-DL.H.265-OTHER",
		"Harbour.Lights.S04E01.1080p.WEB-DL.H.264-GRP")
	ds := Decide(packShow(nil), items, nil, nil, 2060)
	if d := decisionOf(t, ds, 1); d.Do != "grab" {
		t.Errorf("pack: %+v", d)
	}
	for _, id := range []int64{2, 3} {
		if d := decisionOf(t, ds, id); d.Do != "skip" || d.Reason != "The season pack is being taken instead" {
			t.Errorf("episode %d: %+v", id, d)
		}
	}
	if d := decisionOf(t, ds, 4); d.Do != "grab" {
		t.Errorf("another season's episode: %+v", d)
	}
	// A pack still in its window keeps its season's episodes away too.
	waiting := Decide(packShow(func(s *Show) { s.Wait = 21600 }), items, nil, nil, 2060)
	if d := decisionOf(t, waiting, 1); d.Do != "wait" {
		t.Errorf("pack in its window: %+v", d)
	}
	if d := decisionOf(t, waiting, 2); d.Do != "skip" || d.Reason != "The season pack is being taken instead" {
		t.Errorf("episode beside a waiting pack: %+v", d)
	}
}

// A held pack holds its season: a later episode of it is skipped, and so is a
// second pack of it unless a better copy later is asked for.
func TestAHeldPackKeepsItsSeason(t *testing.T) {
	had := []Had{{Episode: "harbour lights|s03", Link: "old", At: 1500}}
	ep := packItems("Harbour.Lights.S03E04.1080p.WEB-DL.H.264-GRP")
	if d := decisionOf(t, Decide(packShow(nil), ep, had, nil, 2060), 1); d.Do != "skip" || d.Reason != "You already have this season's pack" {
		t.Errorf("episode of a held pack: %+v", d)
	}
	second := packItems("Harbour.Lights.S03.2160p.WEB-DL.DV.HDR.H.265-OTHER")
	if d := decisionOf(t, Decide(packShow(nil), second, had, nil, 2060), 1); d.Do != "skip" || d.Reason != "You already have this season's pack" {
		t.Errorf("second pack, later ignore: %+v", d)
	}
}

// The start and the quality filter apply to a pack as to any copy.
func TestAPackBeforeTheStartOrInTheWrongQualityIsNotTaken(t *testing.T) {
	old := packItems(s03)
	old[0].Seen, old[0].Published = 900, 900
	if d := decisionOf(t, Decide(packShow(nil), old, nil, nil, 2060), 1); d.Do != "skip" || d.Reason != "Before your starting point" {
		t.Errorf("pack before since: %+v", d)
	}
	hd := packShow(func(s *Show) { s.Quality = []string{"1080p"} })
	if d := decisionOf(t, Decide(hd, packItems("Harbour.Lights.S03.720p.HDTV.x264-GRP"), nil, nil, 2060), 1); d.Do != "skip" || d.Reason != "720p is switched off" {
		t.Errorf("720p pack on a 1080p follow: %+v", d)
	}
}

// seasonRuns name several seasons, from the re-review's repro.
var seasonRuns = []string{
	"Harbour.Lights.S01-S05.1080p.BluRay.x264-GRP",
	"Harbour.Lights.S01-05.1080p.WEB-DL-GRP",
	"Harbour.Lights.S01.S02.1080p.WEB-DL-GRP",
	"Harbour.Lights.Season.1-3.1080p.WEB-DL-GRP",
}

// notAPack checks that pk is no pack for Decide: an episode follow skips it as
// not an episode, a follow of anything takes it as an ordinary release, and in
// neither does it keep an episode of season 1 away, beside it or once held.
func notAPack(t *testing.T, pk string) {
	t.Helper()
	ep := "Harbour.Lights.S01E05.1080p.WEB-DL-GRP"
	for _, kind := range []string{KindEpisodes, KindAny} {
		s := packShow(func(s *Show) { s.Kind = kind; s.Quality = []string{"2160p", "1080p"} })
		ds := Decide(s, packItems(pk, ep), nil, nil, 2060)
		p, e := decisionOf(t, ds, 1), decisionOf(t, ds, 2)
		if kind == KindEpisodes && (p.Do != "skip" || p.Reason != "Not an episode") {
			t.Errorf("%s, episodes: %+v", pk, p)
		}
		if kind == KindAny && p.Do != "grab" {
			t.Errorf("%s, any: %+v", pk, p)
		}
		if e.Do != "grab" {
			t.Errorf("%s, %s: the episode beside it: %+v", pk, kind, e)
		}
		had := []Had{{Episode: release.Parse(pk).Unit(), Link: "l" + pk, At: 1500}}
		if d := decisionOf(t, Decide(s, packItems(ep), had, nil, 2060), 1); d.Do != "grab" {
			t.Errorf("%s, %s, held: the episode: %+v", pk, kind, d)
		}
	}
}

// Part of a season, or what is not its episodes, is no pack either.
func TestAPartOrTheExtrasOfASeasonIsNotAPack(t *testing.T) {
	for _, pk := range []string{
		"Harbour.Lights.S01.Part.1.1080p.WEB-DL-GRP",
		"Harbour.Lights.S01.Vol.2.1080p.WEB-DL-GRP",
		"Harbour.Lights.S01.Disc.1.1080p.BluRay-GRP",
		"Harbour.Lights.S01.Extras.1080p.BluRay-GRP",
		"Harbour.Lights.S01.Special.1080p.WEB-DL-GRP",
		"Harbour.Lights.S01.Reunion.1080p.WEB-DL-GRP",
		"Harbour.Lights.S01.Bonus.Features.1080p.BluRay-GRP",
		"Harbour.Lights.S01.Behind.the.Scenes.1080p.WEB-DL-GRP",
		"Harbour.Lights.Season.1.Soundtrack.FLAC-GRP",
		"Harbour.Lights.S01.Subpack-GRP",
	} {
		notAPack(t, pk)
	}
}

func TestASeasonRunIsNotAPack(t *testing.T) {
	for _, pk := range seasonRuns {
		notAPack(t, pk)
	}
}

// Under "next", an undated item counts as new only when it was first seen
// after the feed's first poll: that poll's items are the feed's backlog.
func TestAnUndatedFeedsBacklogIsNeverNew(t *testing.T) {
	s := packShow(nil) // from next, Since 1000
	var items []Item
	for i, ti := range []string{"Harbour.Lights.S01.1080p.BluRay-GRP", "Harbour.Lights.S02.1080p.BluRay-GRP",
		"Harbour.Lights.S03.1080p.BluRay-GRP", "Harbour.Lights.S04E01.1080p.WEB-DL-GRP"} {
		items = append(items, Item{ID: int64(i + 1), Title: ti, Link: "l" + ti, Seen: 5000, Published: db.Backlog, R: release.Parse(ti)})
	}
	for _, d := range Decide(s, items, nil, nil, 5060) {
		if d.Do == "grab" {
			t.Errorf("item %d of the backlog: %s %q", d.ItemID, d.Do, d.Reason)
		}
	}
	later := Item{ID: 9, Title: "Harbour.Lights.S04E02.1080p.WEB-DL-GRP", Link: "l9", Seen: 6000, R: release.Parse("Harbour.Lights.S04E02.1080p.WEB-DL-GRP")}
	ds := Decide(s, append(items, later), nil, nil, 6060)
	if d := decisionOf(t, ds, 9); d.Do != "grab" {
		t.Errorf("an undated item first seen on a later poll: %s %q", d.Do, d.Reason)
	}
}

// Only the backlog marker means backlog: a feed's zero or pre-1970 date is
// no date, and the item is new when first seen, as on main.
func TestAZeroOrOldFeedDateIsNotBacklog(t *testing.T) {
	s := packShow(nil) // from next, Since 1000
	ti := "Harbour.Lights.S03E01.1080p.WEB-DL-GRP"
	for _, pub := range []int64{time.Time{}.Unix(), -3600} {
		ds := Decide(s, []Item{{ID: 1, Title: ti, Link: "l", Seen: 5000, Published: pub, R: release.Parse(ti)}}, nil, nil, 5060)
		if d := decisionOf(t, ds, 1); d.Do != "grab" {
			t.Errorf("published %d: %s %q", pub, d.Do, d.Reason)
		}
	}
}
