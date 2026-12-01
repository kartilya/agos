package feeds

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
)

func rssOf(items ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>`)
	for _, it := range items {
		b.WriteString(it)
	}
	b.WriteString(`</channel></rss>`)
	return b.String()
}

func undated(title string) string {
	return `<item><title>` + title + `</title><guid>` + title + `</guid><link>https://feed.example/dl/` + title + `</link></item>`
}

// A feed that gives no dates: what its first poll lists is its backlog, and
// is stored as such; what a later poll adds is new.
func TestAnUndatedFeedsFirstPollIsBacklog(t *testing.T) {
	var mu sync.Mutex
	body := rssOf(undated("Harbour.Lights.S01.1080p.BluRay-GRP"), undated("Harbour.Lights.S02E01.1080p.WEB-DL-GRP"),
		`<item><title>Harbour.Lights.S02E02.1080p.WEB-DL-GRP</title><guid>dated</guid><link>https://feed.example/dl/d</link>`+
			`<pubDate>Mon, 02 Nov 2026 10:00:00 GMT</pubDate></item>`)
	e := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Write([]byte(body))
	}))
	if _, err := e.p.Check(context.Background(), e.feed); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	body = rssOf(undated("Harbour.Lights.S01.1080p.BluRay-GRP"), undated("Harbour.Lights.S02E03.1080p.WEB-DL-GRP"))
	mu.Unlock()
	*e.now = e.now.Add(time.Hour)
	// The poller is handed the feed as it was read before the first poll.
	if _, err := e.p.Check(context.Background(), e.feed); err != nil {
		t.Fatal(err)
	}
	items, _ := e.db.FeedItems(nil, 0)
	got := map[string]int64{}
	for _, it := range items {
		got[it.Title] = it.Published
	}
	want := map[string]int64{
		"Harbour.Lights.S01.1080p.BluRay-GRP":    db.Backlog,
		"Harbour.Lights.S02E01.1080p.WEB-DL-GRP": db.Backlog,
		"Harbour.Lights.S02E02.1080p.WEB-DL-GRP": time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC).Unix(),
		"Harbour.Lights.S02E03.1080p.WEB-DL-GRP": 0,
	}
	for ti, w := range want {
		if got[ti] != w {
			t.Errorf("%s: published %d, want %d", ti, got[ti], w)
		}
	}
}

// A zero or pre-1970 date is no date: never negative, so never read as the
// backlog marker.
func TestAZeroOrOldDateIsNoDate(t *testing.T) {
	for _, s := range []string{"Mon, 01 Jan 0001 00:00:00 +0000", "0001-01-01T00:00:00Z", "Wed, 31 Dec 1969 23:00:00 +0000"} {
		if got := parseDate(s); got != 0 {
			t.Errorf("parseDate(%q) = %d, want 0", s, got)
		}
	}
}
