package api

import "testing"

// The preview tells the story Decide does: with from "next", a season pack
// listed with its episodes is taken and the episodes are not.
func TestPreviewTakesTheSeasonPackOverItsEpisodes(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	e.storeItem(fid, "Zephyr.Harbour.S03.1080p.WEB-DL.H.264-GRP")
	e.storeItem(fid, "Zephyr.Harbour.S03E01.1080p.WEB-DL.H.264-GRP")
	r := e.do("POST", "/api/shows/preview", map[string]any{"name": "Zephyr Harbour",
		"spec": spec("zephyr harbour", func(m map[string]any) { m["from"] = "next"; m["wait"] = 0 })})
	var p struct {
		Grabbed, Skipped int
		Rows             []struct{ Title, Do, Reason string }
	}
	r.json(t, &p)
	if p.Grabbed != 1 || p.Skipped != 1 {
		t.Fatalf("preview: %s", r.body)
	}
	for _, row := range p.Rows {
		switch row.Title {
		case "Zephyr.Harbour.S03.1080p.WEB-DL.H.264-GRP":
			if row.Do != "grab" {
				t.Errorf("pack row %+v", row)
			}
		default:
			if row.Do != "skip" || row.Reason != "The season pack is being taken instead" {
				t.Errorf("episode row %+v", row)
			}
		}
	}
}
