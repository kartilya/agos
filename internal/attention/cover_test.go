package attention

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

func errored(hash, name string) client.Torrent {
	return tor(hash, name, func(t *client.Torrent) {
		t.Status = client.StatusError
		t.Message = "Tracker: [Failure reason \"Unregistered torrent\"]"
	})
}

// coverOf is the cover on the error item for hash; ok is false with none.
func coverOf(t *testing.T, items []Item, hash string) (*CoverInfo, bool) {
	t.Helper()
	for _, i := range items {
		if i.Kind == KindError && i.Hash == hash {
			return i.Cover, i.Cover != nil
		}
	}
	t.Fatalf("no error item for %s", hash)
	return nil, false
}

const lost = "Harbour.Lights.S02E05.1080p.WEB-DL-GRP.mkv"

// holdsLost says pack P holds S02E05.
var holdsLost = &fakePacks{eps: map[string]map[[2]int]bool{"P": {{2, 5}: true}}}

func TestCoverIsASeasonPackOfTheSameShow(t *testing.T) {
	snap := snapOf(
		errored("E", lost),
		tor("P", "Harbour.Lights.S02.1080p.WEB-DL-GRP", nil),
		tor("Q", "Harbour.Lights.S02E05.720p.HDTV-OTHER", nil), // an episode copy: the pack wins
	)
	packs := &fakePacks{eps: map[string]map[[2]int]bool{"P": {{2, 5}: true}}}
	c, ok := coverOf(t, Items(snap, nil, nil, withPacks(packs), nil, now), "E")
	if !ok || *c != (CoverInfo{Kind: "pack", Hash: "P", Name: "Harbour.Lights.S02.1080p.WEB-DL-GRP", More: 1}) {
		t.Errorf("cover = %+v", c)
	}
}

func TestAnErroredOrUnfinishedPackDoesNotCover(t *testing.T) {
	snap := snapOf(
		errored("E", lost),
		errored("P1", "Harbour.Lights.S02.1080p.WEB-DL-GRP"),
		tor("P2", "Harbour.Lights.S02.2160p.WEB-DL-GRP", func(t *client.Torrent) { t.Complete, t.Done, t.Status = false, 40, client.StatusDownloading }),
	)
	packs := &fakePacks{eps: map[string]map[[2]int]bool{"P1": {{2, 5}: true}, "P2": {{2, 5}: true}}}
	c, ok := coverOf(t, Items(snap, nil, nil, withPacks(packs), nil, now), "E")
	if !ok || *c != (CoverInfo{Kind: "none"}) {
		t.Errorf("cover = %+v", c)
	}
}

func TestCoverIsTheSameEpisodeInAnotherRelease(t *testing.T) {
	snap := snapOf(
		errored("E", lost),
		tor("B", "Harbour.Lights.S02E05.720p.HDTV-OTHER", nil),
		tor("A", "Harbour.Lights.S02E05.2160p.WEB-DL-THIRD", nil), // higher resolution is chosen
		tor("M", "Harbour.Lights.S02E04E05.1080p.WEB-DL-GRP", nil),
		tor("X", "Harbour.Lights.S02E06.1080p.WEB-DL-GRP", nil), // another episode
		tor("Y", "Harbour.Lights.S03.1080p.WEB-DL-GRP", nil),    // another season
	)
	c, ok := coverOf(t, Items(snap, nil, nil, base(), nil, now), "E")
	if !ok || *c != (CoverInfo{Kind: "episode", Hash: "A", Name: "Harbour.Lights.S02E05.2160p.WEB-DL-THIRD", More: 2}) {
		t.Errorf("cover = %+v", c)
	}
}

func TestNothingCoversItSaysNone(t *testing.T) {
	snap := snapOf(errored("E", lost), tor("Z", "Other.Show.S02.1080p.WEB-DL-GRP", nil))
	items := Items(snap, nil, nil, base(), nil, now)
	c, ok := coverOf(t, items, "E")
	if !ok || *c != (CoverInfo{Kind: "none"}) {
		t.Errorf("cover = %+v", c)
	}
}

func TestCoverNeedsTheVerySameShow(t *testing.T) {
	for _, c := range []struct{ lost, other string }{
		{"The.Night.Ferry.S01E02.1080p-GRP", "Night.Ferry.S01.1080p-GRP"},
		{"Night.Ferry.S01E02.1080p-GRP", "The.Night.Ferry.S01.1080p-GRP"},
		{"Night.Ferry.2019.S01E02.1080p-GRP", "Night.Ferry.2024.S01.1080p-GRP"},
		{"Night.Ferry.2019.S01E02.1080p-GRP", "Night.Ferry.S01.1080p-GRP"},
		{"Night.Ferry.S01E02.1080p-GRP", "Night.Ferry.2024.S01.1080p-GRP"},
		// A pack of several seasons, or of part of one, is not read as this
		// season's: the parser gives no range.
		{"Night.Ferry.S02E02.1080p-GRP", "Night.Ferry.S01-S03.1080p-GRP"},
		{"Night.Ferry.S01E02.1080p-GRP", "Night.Ferry.S01-03.1080p-GRP"},
		{"Night.Ferry.S01E08.1080p-GRP", "Night.Ferry.S01.Part.1.1080p-GRP"},
		{"Night.Ferry.S01E08.1080p-GRP", "Night.Ferry.S01.Vol.1.1080p-GRP"},
		{"Night.Ferry.S01E08.1080p-GRP", "Night.Ferry.S01.Disc.2.1080p-GRP"},
		{"Night.Ferry.S01E02.1080p-GRP", "Night.Ferry.Complete.Series.1080p-GRP"},
	} {
		snap := snapOf(errored("E", c.lost), tor("O", c.other, nil))
		got, ok := coverOf(t, Items(snap, nil, nil, base(), nil, now), "E")
		if !ok || got.Kind != "none" {
			t.Errorf("%s covered by %s: %+v", c.lost, c.other, got)
		}
	}
}

func TestOnlyASingleEpisodeErrorGetsACover(t *testing.T) {
	snap := snapOf(
		errored("F", "The.Brass.Orchard.2026.1080p.BluRay-GRP"),
		errored("K", "Harbour.Lights.S02.1080p.WEB-DL-GRP"),
		errored("D", "Evening.Desk.2026.11.25.1080p.WEB-GRP"),
		errored("U", "notes.txt"),
		errored("M", "Harbour.Lights.S02E01E02.1080p.WEB-DL-GRP"),
		tor("P", "Harbour.Lights.S02.1080p.WEB-DL-OTHER", nil),
	)
	items := Items(snap, nil, nil, base(), nil, now)
	for _, h := range []string{"F", "K", "D", "U", "M"} {
		if _, ok := coverOf(t, items, h); ok {
			t.Errorf("%s has a cover", h)
		}
	}
	raw, _ := json.Marshal(items)
	if strings.Contains(string(raw), `"cover"`) {
		t.Errorf("a cover key in %s", raw)
	}
}

func TestAnExcludedTorrentStillCovers(t *testing.T) {
	s := withPacks(holdsLost)
	s.ExcludeLabel = "Keep"
	snap := snapOf(errored("E", lost), tor("P", "Harbour.Lights.S02.1080p.WEB-DL-GRP", func(t *client.Torrent) { t.Label = "Keep" }))
	c, ok := coverOf(t, Items(snap, nil, nil, s, nil, now), "E")
	if !ok || c.Kind != "pack" || c.Hash != "P" {
		t.Errorf("cover = %+v", c)
	}
}

func TestCoverJSON(t *testing.T) {
	snap := snapOf(errored("E", lost), tor("P", "Harbour.Lights.S02.1080p.WEB-DL-GRP", nil))
	for _, i := range Items(snap, nil, nil, withPacks(holdsLost), nil, now) {
		if i.Hash != "E" {
			continue
		}
		raw, _ := json.Marshal(i)
		if want := `"cover":{"kind":"pack","hash":"P","name":"Harbour.Lights.S02.1080p.WEB-DL-GRP","more":0}`; !strings.Contains(string(raw), want) {
			t.Errorf("%s lacks %s", raw, want)
		}
	}
	snap = snapOf(errored("E", lost))
	for _, i := range Items(snap, nil, nil, base(), nil, now) {
		raw, _ := json.Marshal(i)
		if want := `"cover":{"kind":"none","hash":"","name":"","more":0}`; !strings.Contains(string(raw), want) {
			t.Errorf("%s lacks %s", raw, want)
		}
	}
}

// scaleSnap is n healthy torrents of many shows, plus errors errored episodes.
func scaleSnap(n, errors int) []client.Torrent {
	ts := make([]client.Torrent, 0, n+errors)
	for i := 0; i < n; i++ {
		ts = append(ts, tor(fmt.Sprintf("h%06d", i), fmt.Sprintf("Show.Number.%d.S%02dE%02d.1080p.WEB-DL-GRP", i/40, i%40/10+1, i%10+1), nil))
	}
	for i := 0; i < errors; i++ {
		ts = append(ts, errored(fmt.Sprintf("e%06d", i), fmt.Sprintf("Show.Number.%d.S01E01.720p.HDTV-OTHER", i)))
	}
	return ts
}

func TestCoverAtScale(t *testing.T) {
	if testing.Short() {
		t.Skip("scale test")
	}
	snap := snapOf(scaleSnap(7000, 50)...)
	start := time.Now()
	items := Items(snap, nil, nil, base(), nil, now)
	took := time.Since(start)
	n := 0
	for _, i := range items {
		if i.Kind == KindError && i.Cover != nil && i.Cover.Kind == "episode" {
			n++
		}
	}
	if n != 50 {
		t.Errorf("%d of 50 errors covered", n)
	}
	if !raceOn && took > 250*time.Millisecond {
		t.Errorf("7,000 torrents took %v", took)
	}
}

func BenchmarkItemsWithCover(b *testing.B) {
	snap := snapOf(scaleSnap(7000, 50)...)
	for i := 0; i < b.N; i++ {
		Items(snap, nil, nil, base(), nil, now)
	}
}

func BenchmarkItemsNoErrors(b *testing.B) {
	snap := snapOf(scaleSnap(7000, 0)...)
	for i := 0; i < b.N; i++ {
		Items(snap, nil, nil, base(), nil, now)
	}
}

// A torrent being hash-checked or moved may not have its data where it was:
// it does not cover.
func TestAHashingOrMovingTorrentDoesNotCover(t *testing.T) {
	both := &fakePacks{eps: map[string]map[[2]int]bool{"P": {{2, 5}: true}}}
	for name, mod := range map[string]func(*client.Torrent){
		"hashing":  func(t *client.Torrent) { t.Hashing, t.Status = true, client.StatusChecking },
		"checking": func(t *client.Torrent) { t.Status = client.StatusChecking },
		"moving":   func(t *client.Torrent) { t.Status = client.StatusMoving },
	} {
		snap := snapOf(errored("E", lost),
			tor("P", "Harbour.Lights.S02.1080p.WEB-DL-GRP", mod),
			tor("Q", "Harbour.Lights.S02E05.720p.HDTV-OTHER", mod))
		c, _ := coverOf(t, Items(snap, nil, nil, withPacks(both), nil, now), "E")
		if c.Kind != CoverNone {
			t.Errorf("%s: cover = %+v", name, c)
		}
	}
}
