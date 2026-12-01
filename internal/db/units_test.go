package db

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Items stored before every release had a unit carry an empty episode; the
// next start fills it (and the key, read the same way) from the title.
func TestOpenGivesOldItemsTheirUnit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agos.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := d.CreateFeed(Feed{Name: "A", URL: "https://feed.example/a", Enabled: true})
	film := "The.Odyssey.2026.2160p.UHD.BluRay.REMUX.DV.HDR-GRP"
	app := "Odyssey.Reader.v3.1.2.macOS-GRP"
	ep := "Severance.S01E02.2160p.WEB-DL.H.265-GRP"
	if _, err := d.AddFeedItems([]FeedItem{
		{FeedID: fid, GUID: "1", Title: film, Seen: 10, Key: "the odyssey 2026 2160p uhd bluray remux dv hdr grp"},
		{FeedID: fid, GUID: "2", Title: app, Seen: 10, Key: "odyssey reader v3 1 2 macos grp"},
		{FeedID: fid, GUID: "3", Title: ep, Seen: 10, Key: "severance", Episode: "severance|s01e02"},
		{FeedID: fid, GUID: "4", Title: "", Seen: 10},
	}); err != nil {
		t.Fatal(err)
	}
	d.Close()

	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	items, _ := d.FeedItems(nil, 0)
	want := map[string][2]string{
		"1": {"the odyssey 2026", "the odyssey 2026|film"},
		"2": {"odyssey reader v3 1 2 macos grp", "odyssey reader|release odyssey reader v3 1 2"},
		"3": {"severance", "severance|s01e02"},
		"4": {"", ""},
	}
	for _, it := range items {
		if got := [2]string{it.Key, it.Episode}; got != want[it.GUID] {
			t.Errorf("item %s: %q, want %q", it.GUID, got, want[it.GUID])
		}
	}
	if n, err := d.BackfillUnits(); err != nil || n != 0 {
		t.Errorf("a second backfill changed %d rows (%v)", n, err)
	}
}

func TestBackfillUnitsIsFastForAHundredThousandItems(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("a timing check; meaningless under -short or the race detector")
	}
	d := openTemp(t)
	fid, _ := d.CreateFeed(Feed{Name: "A", URL: "https://feed.example/a", Enabled: true})
	var items []FeedItem
	for i := 0; i < 100_000; i++ {
		title := fmt.Sprintf("Film.Number.%d.%d.1080p.WEB-DL.H.264-GRP", i, 1950+i%70)
		if i%2 == 1 {
			title = fmt.Sprintf("Some.App.v%d.%d.x64-GRP", i/100, i%100)
		}
		items = append(items, FeedItem{FeedID: fid, GUID: fmt.Sprint(i), Title: title, Seen: int64(i)})
	}
	if _, err := d.AddFeedItems(items); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	n, err := d.BackfillUnits()
	if err != nil || n != 100_000 {
		t.Fatalf("backfilled %d (%v)", n, err)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("backfill of 100k rows took %v", took)
	} else {
		t.Logf("backfill of 100k rows took %v", took)
	}
	start = time.Now()
	if n, _ := d.BackfillUnits(); n != 0 {
		t.Errorf("second pass changed %d", n)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a pass with nothing to do took %v", took)
	}
}
