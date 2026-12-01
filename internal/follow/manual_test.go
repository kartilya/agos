package follow

import (
	"testing"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

// An episode picked from a feed by hand (no follow made the grab) counts as
// held by the follow that watches its show: another copy of it is not taken.
func TestAnEpisodePickedByHandIsNotTakenAgain(t *testing.T) {
	s := packShow(nil)
	s.Since = 0
	mine := "Harbour.Lights.S02E05.1080p.WEB-DL-GRP"
	again := "Harbour.Lights.S02E05.1080p.WEB-DL-OTHER"
	next := "Harbour.Lights.S02E06.1080p.WEB-DL-GRP"
	item := func(id int64, title string) db.FeedItem {
		r := release.Parse(title)
		return db.FeedItem{ID: id, FeedID: 1, Title: title, Link: "l" + title, Seen: 5000, Published: 5000, Key: r.Key, Episode: r.Unit()}
	}
	stored := []db.FeedItem{item(1, mine), item(2, again), item(3, next)}
	grabs := []db.Grab{
		{Title: mine, Link: "l" + mine, Hash: "AA", State: "grabbed", Source: "manual", At: 5001},
		{Title: "Another.Show.S01E01.1080p.WEB-DL-GRP", Link: "lz", Hash: "BB", State: "grabbed", Source: "manual", At: 5001},
	}
	in := BuildInputs(s, 7, stored, grabs, 5060)
	if len(in.Had) != 1 || in.Had[0].Hash != "AA" {
		t.Fatalf("had = %+v, want only the picked episode of this show", in.Had)
	}
	got := map[int64]string{}
	for _, d := range Decide(s, in.Items, in.Had, nil, 5060) {
		got[d.ItemID] = d.Do
	}
	if got[1] == "grab" || got[2] == "grab" || got[3] != "grab" {
		t.Errorf("decisions %v, want the picked episode left alone and the next one taken", got)
	}
}
