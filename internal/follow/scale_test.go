package follow

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

// seriesName spells n in letters, so the release parser sees words, not numbers.
func seriesName(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	w := ""
	for i := 0; i < 4; i++ {
		w += string(letters[n%26])
		n /= 26
	}
	return "Show " + w
}

// scaleDB fills a database with a busy feed's retention: 100,000 items across
// 2,000 series, and 60 enabled shows that have nothing to grab.
func scaleDB(tb testing.TB, now int64) *db.DB {
	d, err := db.Open(filepath.Join(tb.TempDir(), "agos.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { d.Close() })
	fid, err := d.CreateFeed(db.Feed{Name: "Main", URL: "http://feed.example/k", Enabled: true, Created: 1})
	if err != nil {
		tb.Fatal(err)
	}
	const series, perSeries = 2000, 50
	items := make([]db.FeedItem, 0, series*perSeries)
	copies := []string{"1080p.WEB-DL", "2160p.WEB-DL.HDR", "720p.HDTV", "2160p.WEB-DL.DV.HDR"}
	for s := 0; s < series; s++ {
		for e := 0; e < perSeries; e++ {
			title := fmt.Sprintf("%s.S%02dE%02d.%s-GRP", seriesName(s), 1+e/10, 1+e%10, copies[e%len(copies)])
			r := release.Parse(title)
			seen := now - int64((s*perSeries+e)%(80*24*3600))
			items = append(items, db.FeedItem{FeedID: fid, GUID: title, Title: title, Link: "http://feed.example/k/" + title,
				Published: seen, Seen: seen, Key: r.Key, Episode: r.Unit()})
		}
	}
	if n, err := d.AddFeedItems(items); err != nil || n != len(items) {
		tb.Fatalf("stored %d of %d: %v", n, len(items), err)
	}
	for i := 0; i < 60; i++ {
		sp := Show{Match: Match{Mode: "is", Words: []string{seriesName(i * 30)[5:]}}, Copies: "best", Wait: 21600, From: "next", Later: "ignore", Since: now}
		sp.Match.Words = []string{"show", seriesName(i * 30)[5:]}
		raw, _ := json.Marshal(sp)
		if _, err := d.CreateShow(db.ShowRow{Name: fmt.Sprintf("Show %d", i), Spec: string(raw), Enabled: true, Created: 1}); err != nil {
			tb.Fatal(err)
		}
	}
	return d
}

func TestATickOverAHundredThousandItemsIsQuick(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	d := scaleDB(t, now.Unix())
	e := &Engine{DB: d, Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.Tick(context.Background()) // warm the page cache
	start := time.Now()
	if n := e.Tick(context.Background()); n != 0 {
		t.Fatalf("grabbed %d", n)
	}
	took := time.Since(start)
	t.Logf("one tick over 100,000 items and 60 shows: %v", took)
	if took > 500*time.Millisecond && !raceOn {
		t.Fatalf("a tick took %v, want under 500ms", took)
	}
}

func TestSeriesItemsMatchTheOldFullScanAcrossChunks(t *testing.T) {
	now := int64(1_800_000_000)
	d := scaleDB(t, now)
	sr, err := LoadSeries(d)
	if err != nil {
		t.Fatal(err)
	}
	// "show" alone matches all 2,000 series: four chunks of keys.
	sp := Show{Match: Match{Mode: "contains", Words: []string{"show"}}}
	got, n, err := sr.Items(d, sp, 0)
	if err != nil || n != 2000 {
		t.Fatalf("%d series, %v", n, err)
	}
	all, err := d.FeedItems(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var want []db.FeedItem
	for _, it := range all {
		if sp.Matches(it.Key) {
			want = append(want, it)
		}
	}
	if len(got) != len(want) || len(got) != 100000 {
		t.Fatalf("got %d items, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i].ID != want[i].ID {
			t.Fatalf("item %d: %d, want %d", i, got[i].ID, want[i].ID)
		}
	}
	// Limited to a feed with no items: nothing, and no series.
	sp.Feeds = []int64{999}
	if items, n, _ := sr.Items(d, sp, 0); len(items) != 0 || n != 0 {
		t.Fatalf("another feed: %d items, %d series", len(items), n)
	}
}
