package release

import "testing"

// A bare episode range or a disc number after the season marker is part of
// a season, not all of it; audio and codec numbers after other words are not.
func TestANumberRangeOrDiscAfterTheSeasonIsNotAPack(t *testing.T) {
	for _, name := range []string{
		"Harbour.Lights.S02.01-05.1080p.WEB-DL-GRP",
		"Harbour Lights S02 1-6 1080p",
		"Harbour.Lights.S02.(01-06).1080p-GRP",
		"Harbour Lights S02 01-12 1080p WEB-DL-GRP",
		"Harbour Lights - Season 2 [ 2026 ] [ MKV | 1080p ] [ Harbour.Lights.S02.01-06.1080p.WEB-DL-GRP ]",
		"Harbour.Lights.S02.DVD.1-GRP",
		"Harbour.Lights.S02.BD.2.1080p-GRP",
		"Harbour.Lights.S02.Disc.3.1080p-GRP",
		"Harbour.Lights.S02.D1.1080p-GRP",
	} {
		if r := Parse(name); r.Pack {
			t.Errorf("not a whole season: %s", name)
		}
	}
	for _, name := range []string{
		"Harbour.Lights.S02.1080p.WEB-DL.DDP5.1.H.264-GRP",
		"Harbour.Lights.S02.1080p.WEB-DL.AAC2.0.H.264-GRP",
		"Harbour.Lights.S02.2160p.BluRay.TrueHD.7.1.Atmos-GRP",
		"Harbour.Lights.S02.2026.1080p.BluRay.10bit.x265-GRP",
		"Harbour.Lights.S02.DVD9.NTSC-GRP",
	} {
		if r := Parse(name); !r.Pack {
			t.Errorf("a whole season: %s", name)
		}
	}
}

// The tags real whole-season packs carry after the season marker.
func TestRealPackTagsKeepAPack(t *testing.T) {
	for _, name := range []string{
		"Harbour.Lights.S02.1080p.iP.WEB-DL.AAC2.0.HFR.H.264-GRP",
		"Harbour.Lights.S02.1080p.iPlayer.WEB-DL.AAC2.0.H.264-GRP",
		"Harbour.Lights.S02.Remastered.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP",
		"Harbour.Lights.S02.2160p.UHD.Blu-ray.Remux.HDR10.DoVi.CMv4.0.HEVC.DTS-HD.MA.5.1-GRP",
		"Harbour.Lights.S02.2160p.UHD.BluRay.TrueHD.7.1.Atmos.DV.HDR10P.x265-GRP",
		"Harbour.Lights.S02.2160p.WEB-DL.HDR10Plus.H.265-GRP",
		"Harbour.Lights.S02.1080p.BluRay.DTS-HD.MA5.1.H.264-GRP",
		"Harbour.Lights.S02.2160p.WEB-DL.DD5.1.MULTISUBS.H.265-GRP",
		"Harbour.Lights.S02.1080p.WEB-DL.MULTi-Subs.H.264-GRP",
		"Harbour.Lights.S02.UNCENSORED.MAX.WEB-DL.DDP2.0.H.265-GRP",
		"Harbour.Lights.S02.1080p.ABCiView.WEB-DL.AAC2.0.H.264-GRP",
		"Harbour.Lights.S02.1080p.Amazon.WEB-DL.DD+.2.0.x264-GRP",
		"Harbour Lights S02 1080p Netflix WEB-DL DD+ 2.0 x264-GRP",
		"Harbour.Lights.S02.1080p.Hulu.WEB-DL.AAC2.0.H.264-GRP",
		"Harbour.Lights.S02.1080p.Disney.WEB-DL.DDP5.1.H.264-GRP",
		"Harbour.Lights.S02.1152p.AAC2.0.H.264-GRP",
		"Harbour.Lights.S02.1080p.WEB-DL.VOSTFR.H.264-GRP",
		"Harbour.Lights.S02.WS.DVDRip.x264-GRP",
		"Harbour.Lights.S02.PAL.DVDR-GRP",
		"Harbour.Lights.S02.1080p.WEB-DL.ENGSUB.H.264-GRP",
		"Harbour.Lights.S02.480p.DVDRip.6CH.x265.HEVC-GRP",
		"Harbour.Lights.S02.1080p.WEBRip.AAC2.0.H.264 GRP",
		"Harbour.Lights.S02.1080p.HDTV.x264.AAC.MVGroup",
		"Harbour Lights (2026) S02 (720p TUBI WEB-DL H264 SDR AAC 2.0 English - GRP)",
		"Harbour Lights (2026) S02 (1080p BluRay x265 10bit AAC 5.1 Silence)",
		"Harbour.Lights.S02.1080p.WEB.h264-GRP[eztv.re]",
		"Harbour.Lights.S02.1080p.WEB.h264-GRP.[TGx]",
		"Harbour.Lights.S02.1080p.WEB.h264-GRP-xpost",
		"Harbour.Lights.S02.1080p.WEB.h264-GRP-Obfuscated",
	} {
		if r := Parse(name); !r.Pack || r.Season != 2 {
			t.Errorf("a whole season: %s (pack %v season %d)", name, r.Pack, r.Season)
		}
	}
	// A word that names a part of a season still does, group or not.
	for _, name := range []string{
		"Harbour.Lights.S02.1080p.WEB-DL.H.264.Extras",
		"Harbour.Lights.S02.1080p.HDTV.x264.Special",
		"Harbour.Lights.S02.Extras",
		"Harbour.Lights.S02.Fresh.Start.1080p.WEB-DL-GRP",
	} {
		if r := Parse(name); r.Pack {
			t.Errorf("not a whole season: %s", name)
		}
	}
}

func TestAnEpisodeNumberOrDiscRightAfterTheSeasonIsNotAPack(t *testing.T) {
	for _, name := range []string{"Harbour.Lights.S02.2.1080p.WEB-DL-GRP", "Harbour.Lights.S02.DVD1.1080p.WEB-DL-GRP"} {
		if Parse(name).Pack {
			t.Errorf("not a whole season: %s", name)
		}
	}
	if !Parse("Harbour.Lights.S02.2026.1080p.WEB-DL-GRP").Pack {
		t.Error("a year after the season marker is not a whole season")
	}
}
