package release

import "testing"

// Only one whole season is a pack. After the season marker only the
// technical words the parser knows may follow (quality, source, codec,
// audio, HDR, language, a year, REPACK/PROPER, the group); anything else
// says the release is part of a season or not its episodes.
func TestOnlyAWholeSeasonIsAPack(t *testing.T) {
	packs := []string{
		"Harbour.Lights.S02.1080p.WEB-DL.H.264-GRP",
		"Harbour.Lights.S02.2160p.AMZN.WEB-DL.DDP5.1.Atmos.DV.HDR.H.265-GRP",
		"Harbour.Lights.S02.1080p.BluRay.REMUX.AVC.DTS-HD.MA.5.1-GRP",
		"Harbour.Lights.S02.COMPLETE.720p.HDTV.x264-GRP",
		"Harbour.Lights.S02.REPACK.1080p.NF.WEBRip.DDP5.1.x264-GRP",
		"Harbour.Lights.S02.MULTi.1080p.WEB.H264-GRP",
		"Harbour.Lights.S02.2026.1080p.WEB-DL.AAC2.0.H.264-GRP",
		"Harbour.Lights.S02.1080p.BluRay.10bit.HEVC.x265-GRP",
		"Harbour.Lights.S02.iNTERNAL.1080p.WEB.h264-GRP",
		"Harbour.Lights.S02.GERMAN.DL.1080p.WEB.x264-GRP",
		"Harbour.Lights.Season.2.1080p.HMAX.WEB-DL.DD+5.1.H.264-GRP",
		"Harbour.Lights.S02-GRP",
		"Harbour.Lights.S02",
		"Harbour Lights - Season 2 [ 2026 ] [ MKV | H.265 | WEB-DL | 2160p ] [ Harbour.Lights.Season2.2160p.WEB-DL.DDP5.1.H.265-GRP ]",
	}
	for _, name := range packs {
		if r := Parse(name); !r.Pack || r.Season != 2 {
			t.Errorf("should be a pack: %s (pack %v season %d)", name, r.Pack, r.Season)
		}
	}
	notPacks := []string{
		"Harbour.Lights.S02.Part.1.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Pt.2.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Vol.1.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Volume.2.1080p.BluRay-GRP",
		"Harbour.Lights.S02.Disc.1.1080p.BluRay-GRP",
		"Harbour.Lights.S02.Disk.2.1080p.BluRay-GRP",
		"Harbour.Lights.S02.E01-E05.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Extras.1080p.BluRay-GRP",
		"Harbour.Lights.S02.Special.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Specials.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Bonus.Features.1080p.BluRay-GRP",
		"Harbour.Lights.S02.Featurettes.1080p.BluRay-GRP",
		"Harbour.Lights.S02.Reunion.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Behind.the.Scenes.1080p.WEB-DL-GRP",
		"Harbour.Lights.Season.2.Soundtrack.FLAC-GRP",
		"Harbour.Lights.S02.OST.FLAC-GRP",
		"Harbour.Lights.S02.Sample.1080p.WEB-DL-GRP",
		"Harbour.Lights.S02.Subs.SRT-GRP",
		"Harbour.Lights.S02.Subpack-GRP",
		"Harbour Lights - Season 2 - Extras [ 2026 ] [ MKV | 1080p ] [ Harbour Lights Season 2 Extras 1080p ]",
		"Harbour Lights - Season 2 [ 2026 ] [ MKV | 1080p ] [ Harbour.Lights.S02.Extras.1080p.BluRay-GRP ]",
	}
	for _, name := range notPacks {
		if r := Parse(name); r.Pack || r.EpisodeKey() != "" && r.Episode < 0 {
			t.Errorf("should not be a pack: %s (pack %v season %d key %q)", name, r.Pack, r.Season, r.EpisodeKey())
		}
	}
}
