package attention

import (
	"testing"
)

const (
	tidePoolLost = "Tide.Pool.S02E05.The.Long.Way.Round.2160p.WEB-DL.AAC2.0.H.265-ONE.mkv"
	tidePool2160 = "Tide.Pool.2026.S02.2160p.WEB-DL.AAC2.0.H.265-GRP"
	tidePool1080 = "Tide.Pool.2026.S02.1080p.WEB-DL.AAC2.0.H.264-GRP"
)

func holding(season, episode int, hashes ...string) *fakePacks {
	p := &fakePacks{eps: map[string]map[[2]int]bool{}}
	for _, h := range hashes {
		p.eps[h] = map[[2]int]bool{{season, episode}: true}
	}
	return p
}

// A pack named with a year the episode's name lacks may be the same show
// ("Tide.Pool.S02E05" and "Tide.Pool.2026.S02") or a remake: it is named as a
// similar name to check, never as the season pack.
func TestAPackWhoseNameAddsAYearIsNamedAsSimilar(t *testing.T) {
	snap := snapOf(
		errored("E", tidePoolLost),
		tor("P1", tidePool1080, nil),
		tor("P2", tidePool2160, nil),
		tor("S1", "Tide.Pool.S01.2160p.WEB-DL.AAC2.0.H.265-OTHER", nil), // another season
	)
	c, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(2, 5, "P1", "P2", "S1")), nil, now), "E")
	if !ok || *c != (CoverInfo{Kind: "similar", Hash: "P2", Name: tidePool2160, More: 1}) {
		t.Errorf("cover = %+v", c)
	}
}

func TestSimilarWorksWhenTheLostNameHasTheYear(t *testing.T) {
	snap := snapOf(
		errored("E", "Tide.Pool.2026.S02E05.1080p.WEB-DL-GRP"),
		tor("P", "Tide.Pool.S02.1080p.WEB-DL-GRP", nil),
	)
	c, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(2, 5, "P")), nil, now), "E")
	if !ok || *c != (CoverInfo{Kind: "similar", Hash: "P", Name: "Tide.Pool.S02.1080p.WEB-DL-GRP", More: 0}) {
		t.Errorf("cover = %+v", c)
	}
}

func TestSimilarIsAnotherCopyOfTheEpisodeToo(t *testing.T) {
	snap := snapOf(
		errored("E", "Tide.Pool.S02E05.1080p.WEB-DL-GRP"),
		tor("C", "Tide.Pool.2026.S02E05.2160p.WEB-DL-OTHER", nil),
	)
	c, ok := coverOf(t, Items(snap, nil, nil, base(), nil, now), "E")
	if !ok || *c != (CoverInfo{Kind: "similar", Hash: "C", Name: "Tide.Pool.2026.S02E05.2160p.WEB-DL-OTHER", More: 0}) {
		t.Errorf("cover = %+v", c)
	}
}

// A remake shares its name but for the year, so a name that differs by a
// year is never said to be the season pack or another copy.
func TestAYearApartIsNeverAConfirmedCover(t *testing.T) {
	for _, c := range []struct{ lost, other string }{
		{"Night.Ferry.S01E05.2160p.WEB-DL-GRP", "Night.Ferry.1980.S01.1080p.BluRay-GRP"},
		{"Night.Ferry.1980.S01E05.1080p.BluRay-GRP", "Night.Ferry.S01.2160p.WEB-DL-GRP"},
		{"Night.Ferry.S01E05.2160p.WEB-DL-GRP", "Night.Ferry.1980.S01E05.1080p.BluRay-GRP"},
	} {
		snap := snapOf(errored("E", c.lost), tor("O", c.other, nil))
		got, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(1, 5, "O")), nil, now), "E")
		if !ok || got.Kind != "similar" {
			t.Errorf("%s with %s: %+v", c.lost, c.other, got)
		}
	}
}

// Nothing is offered when the names differ by more than one year at the end.
func TestSimilarNeedsTheSameNameButForOneYear(t *testing.T) {
	for _, c := range []struct{ lost, other string }{
		{"Night.Ferry.1980.S01E05.1080p-GRP", "Night.Ferry.2024.S01.1080p-GRP"},   // two different years
		{"The.Night.Ferry.S01E05.1080p-GRP", "Night.Ferry.2024.S01.1080p-GRP"},    // an article apart as well
		{"Night.Ferry.S01E05.1080p-GRP", "Night.Ferry.Legacy.2024.S01.1080p-GRP"}, // another word
		{"Night.Ferry.S01E05.1080p-GRP", "2024.Night.Ferry.S01.1080p-GRP"},        // the year is not at the end
		{"Night.Ferry.S02E05.1080p-GRP", "Night.Ferry.2024.S01.1080p-GRP"},        // another season
		{"1923.S01E05.1080p-GRP", "1923.2022.S02.1080p-GRP"},                      // another season of a show named for a year
		{"Night.Ferry.S01E05.1080p-GRP", "Night.Ferry.2024.S01E06.1080p-GRP"},     // another episode
		{"Night.Ferry.S01E05.1080p-GRP", "Night.Ferry.2024.S01-S02.1080p-GRP"},    // several seasons
		{"Night.Ferry.S01E05.1080p-GRP", "Night.Ferry.2024.S01.Part.1.1080p-GRP"}, // part of a season
		{"Night.Ferry.2024.11.25.1080p-GRP", "Night.Ferry.2024.S01.1080p-GRP"},    // a dated episode gets no cover at all
	} {
		snap := snapOf(errored("E", c.lost), tor("O", c.other, nil))
		got, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(1, 5, "O")), nil, now), "E")
		if ok && got.Kind != "none" {
			t.Errorf("%s with %s: %+v", c.lost, c.other, got)
		}
	}
}

// A show named only by a year has no name left without it.
func TestAShowNamedByAYearHasNoSimilarName(t *testing.T) {
	snap := snapOf(errored("E", "Night.Ferry.1923.S01E05.1080p-GRP"), tor("O", "1923.S01.1080p-GRP", nil))
	got, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(1, 5, "O")), nil, now), "E")
	if !ok || got.Kind != "none" {
		t.Errorf("cover = %+v", got)
	}
}

// With the name under two different years in the client, there is no saying
// which the episode belongs to.
func TestTwoYearsOfOneNameOfferNothing(t *testing.T) {
	snap := snapOf(
		errored("E", "Night.Ferry.S01E05.2160p.WEB-DL-GRP"),
		tor("A", "Night.Ferry.1980.S01.1080p.BluRay-GRP", nil),
		tor("B", "Night.Ferry.2024.S01.2160p.WEB-DL-GRP", nil),
	)
	got, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(1, 5, "A", "B")), nil, now), "E")
	if !ok || *got != (CoverInfo{Kind: "none"}) {
		t.Errorf("cover = %+v", got)
	}
}

// A similar pack is held to the same proof as any pack: its files hold the
// episode, and it is finished and healthy.
func TestASimilarPackMustHoldTheEpisode(t *testing.T) {
	snap := snapOf(errored("E", tidePoolLost), tor("P", tidePool2160, nil))
	for name, packs := range map[string]*fakePacks{
		"files not read": {eps: map[string]map[[2]int]bool{}},
		"other episodes": holding(2, 4, "P"),
	} {
		got, ok := coverOf(t, Items(snap, nil, nil, withPacks(packs), nil, now), "E")
		if !ok || got.Kind != "none" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	snap = snapOf(errored("E", tidePoolLost), errored("P", tidePool2160))
	got, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(2, 5, "P")), nil, now), "E")
	if !ok || got.Kind != "none" {
		t.Errorf("errored pack: %+v", got)
	}
}

// A cover under the very same name wins, and similar names are not counted
// with it.
func TestTheSameNameWinsOverASimilarOne(t *testing.T) {
	snap := snapOf(
		errored("E", tidePoolLost),
		tor("P", tidePool2160, nil),
		tor("C", "Tide.Pool.S02E05.720p.HDTV-OTHER", nil),
	)
	c, ok := coverOf(t, Items(snap, nil, nil, withPacks(holding(2, 5, "P")), nil, now), "E")
	if !ok || *c != (CoverInfo{Kind: "episode", Hash: "C", Name: "Tide.Pool.S02E05.720p.HDTV-OTHER", More: 0}) {
		t.Errorf("cover = %+v", c)
	}
}
