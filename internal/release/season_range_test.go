package release

import "testing"

// A run of seasons is not a season pack: it names no one season, so it has no
// episode key and is an ordinary release of its show.
func TestASeasonRangeIsNotASeasonPack(t *testing.T) {
	for _, name := range []string{
		"Harbour.Lights.S01-S05.1080p.BluRay.x264-GRP",
		"Harbour.Lights.S01-05.1080p.WEB-DL-GRP",
		"Harbour.Lights.S01.S02.1080p.WEB-DL-GRP",
		"Harbour.Lights.Season.1-3.1080p.WEB-DL-GRP",
		"Harbour.Lights.Seasons.1-3.1080p.WEB-DL-GRP",
		"Harbour Lights - Season 1 & 2 [ 2026 ] [ MKV | 1080p ] [ Harbour.Lights.Season.1.&.2.1080p.WEB-DL-GRP ]",
		"Harbour Lights - Seasons 1-3 [ 2026 ] [ MKV | 1080p ] [ Harbour.Lights.S01-S03.1080p.WEB-DL-GRP ]",
		"Harbour.Lights.Complete.Series.1080p.BluRay.x264-GRP",
	} {
		r := Parse(name)
		if r.Pack || r.EpisodeKey() != "" || r.Kind() == "episode" || r.Kind() == "" {
			t.Errorf("%s: pack %v season %d key %q kind %q", name, r.Pack, r.Season, r.EpisodeKey(), r.Kind())
		}
	}
	// One season, with hyphens only in its quality and group, is a pack.
	for _, name := range []string{
		"Show.S02.1080p.WEB-DL.H.264-GRP",
		"Show.Season.2.2160p.WEB-DL.DDP5.1.H.265-GRP",
		"Show - Season 2 [ 2026 ] [ MKV | H.265 | WEB-DL | 2160p ] [ Show.Season2.2160p.WEB-DL.DDP5.1.H.265-GRP ]",
	} {
		if r := Parse(name); !r.Pack || r.Season != 2 || r.EpisodeKey() != "show|s02" {
			t.Errorf("%s: pack %v season %d key %q", name, r.Pack, r.Season, r.EpisodeKey())
		}
	}
}
