package api

import (
	"testing"
)

// The title search, the show list and the preview count films and other
// releases, not only episodes.
func TestShowRoutesIncludeFilmsAndOtherReleases(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	e.storeItem(fid, "The.Odyssey.2026.2160p.UHD.BluRay.REMUX.DV.HDR-GRP")
	e.storeItem(fid, "The.Odyssey.2026.1080p.WEB-DL.H.264-OTHER")
	e.storeItem(fid, "Odyssey.Reader.v3.1.2.macOS-GRP")

	var titles struct {
		Titles []struct {
			Title, Key, Usual string
			Count             int
		}
	}
	e.do("GET", "/api/shows/titles?q=odyssey", nil).json(t, &titles)
	got := map[string]int{}
	for _, tt := range titles.Titles {
		got[tt.Title] = tt.Count
		if tt.Usual != "" {
			t.Errorf("%q has a usual copy %q", tt.Title, tt.Usual)
		}
	}
	if len(got) != 2 || got["The Odyssey (2026)"] != 2 || got["Odyssey.Reader.v3.1.2.macOS-GRP"] != 1 {
		t.Errorf("titles = %+v", titles)
	}

	var s showBody
	e.do("POST", "/api/shows", map[string]any{"name": "Odyssey", "enabled": true,
		"spec": spec("odyssey", func(m map[string]any) {
			m["kind"] = "any"
			m["match"] = map[string]any{"mode": "contains", "words": []string{"odyssey"}}
		})}).json(t, &s)
	// The REMUX DV.HDR copy cannot be bettered and is taken; the app, with
	// nothing to rank, is taken at once.
	if s.Titles != 2 || s.Usual != "" || s.Waiting != 0 || s.Text != "Get the best copy of every Odyssey release on your feeds, waiting up to 6 hours for a better one." {
		t.Errorf("show = %+v", s)
	}

	r := e.do("POST", "/api/shows/preview", map[string]any{"name": "Odyssey",
		"spec": spec("odyssey", func(m map[string]any) {
			m["kind"] = "any"
			m["match"] = map[string]any{"mode": "contains", "words": []string{"odyssey"}}
			m["wait"] = 0
			m["quality"] = []string{"2160p", "1080p"}
		})})
	var p struct {
		Grabbed, Skipped int
		Rows             []struct{ Title, Do, Reason, Episode, Quality string }
	}
	r.json(t, &p)
	if p.Grabbed != 2 || p.Skipped != 1 || len(p.Rows) != 3 {
		t.Fatalf("preview: %s", r.body)
	}
	for _, row := range p.Rows {
		switch row.Title {
		case "Odyssey.Reader.v3.1.2.macOS-GRP":
			if row.Do != "grab" || row.Episode != "v3.1.2" || row.Quality != "" {
				t.Errorf("app row %+v", row)
			}
		case "The.Odyssey.2026.2160p.UHD.BluRay.REMUX.DV.HDR-GRP":
			if row.Do != "grab" || row.Episode != "2026" || row.Quality != "2160p DV.HDR" {
				t.Errorf("film row %+v", row)
			}
		default:
			if row.Do != "skip" || row.Reason != "A better copy of this release was listed" || row.Episode != "2026" {
				t.Errorf("film row %+v", row)
			}
		}
	}
}
