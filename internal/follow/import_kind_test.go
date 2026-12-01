package follow

import (
	"testing"

	"getagos.app/agos/internal/release"
)

// An imported follow takes episodes only, as it did in ruTorrent: a complete
// series, a multi-season pack, extras, a soundtrack or an artbook that shares
// the name is never grabbed. The owner holds seasons 1 and 2 as packs.
func TestAnImportedFollowTakesEpisodesOnly(t *testing.T) {
	for _, mode := range []string{"is", "starts"} {
		s := Show{Match: Match{Mode: mode, Words: []string{"harbour", "lights"}}, Copies: "best",
			Quality: []string{"2160p", "1080p"}, Extras: release.Extras{HDR: true}, Wait: 21600,
			From: "next", Later: "ignore", Since: 1000}
		titles := []string{
			"Harbour Lights - Complete Series [ 2026 ] [ MKV | H.264 | WEB-DL | 1080p ] [ Harbour.Lights.Complete.Series.1080p.WEB-DL.H.264-GRP ]",
			"Harbour Lights - Behind the Scenes [ 2026 ] [ MKV | H.264 | WEB-DL | 1080p ] [ Harbour.Lights.Behind.the.Scenes.1080p.WEB-DL.H.264-GRP ]",
			"Harbour.Lights.Complete.Series.1080p.BluRay.x264-GRP",
			"Harbour.Lights.Seasons.1-3.1080p.WEB-DL-GRP",
			"Harbour.Lights.2x05.1080p.HDTV.x264-GRP",
			"Harbour.Lights.OST.FLAC-GRP",
			"Harbour.Lights.Artbook.PDF-GRP",
		}
		var items []Item
		for i, ti := range titles {
			items = append(items, Item{ID: int64(i + 1), Title: ti, Link: "l" + ti, Seen: 2000, Published: 2000, R: release.Parse(ti)})
		}
		var had []Had
		for _, ep := range []string{"harbour lights|s01", "harbour lights|s02"} {
			had = append(had, Had{Episode: ep, Link: "x" + ep, At: 1})
		}
		for _, d := range Decide(s, items, had, nil, 2000+21600+60) {
			t.Logf("%-7s %-5s %-60.60s %s", mode, d.Do, titles[d.ItemID-1], d.Reason)
			if d.Do == "grab" || d.Do == "wait" {
				t.Errorf("%s: %s %q (%s)", mode, d.Do, titles[d.ItemID-1], d.Reason)
			}
		}
	}
}
