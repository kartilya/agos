package feeds

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A body of "&#" with no ';' used to be scanned to its end once per "&#":
// 2 MiB took 15 s. It is now read once.
func TestDropBadRefsReadsABodyOnce(t *testing.T) {
	body := []byte(strings.Repeat("&#", 1<<20))
	start := time.Now()
	out := dropBadRefs(body)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("2 MiB of unfinished references took %v", d)
	}
	if string(out) != string(body) {
		t.Error("unfinished references must pass through unchanged")
	}
}

func TestDropBadRefsKeepsItsRules(t *testing.T) {
	for in, want := range map[string]string{
		"a&#65;b":            "a&#65;b",        // a legal character stays
		"a&#x1;b":            "ab",             // a forbidden one goes
		"a&#0;b&#11;c":       "abc",            //
		"a&#xZZ;b":           "a&#xZZ;b",       // not a number: left as text
		"a&#00000065;b":      "a&#00000065;b",  // ';' at the 10th byte: still a reference
		"a&#00000001;b":      "ab",             //
		"a&#000000001;b&#1;": "a&#000000001;b", // ';' past it: left as text, the next one still read
		"tail&#":             "tail&#",         //
		"tail&#12":           "tail&#12",       //
		"x &#no; y; &#8; z":  "x &#no; y;  z",  //
	} {
		if got := string(dropBadRefs([]byte(in))); got != want {
			t.Errorf("dropBadRefs(%q) = %q, want %q", in, got, want)
		}
	}
}

// A title far longer than any release name is not stored, and the poll that
// meets one finishes at once.
func TestCheckSkipsAnOverlongTitle(t *testing.T) {
	long := "Show.S01." + strings.Repeat("-xpost", 8000)
	body := rssOf(
		`<item><title>`+long+`</title><guid>g1</guid><link>https://feed.example/dl/1</link></item>`,
		undated("Harbour.Lights.S02E05.1080p.WEB-DL-GRP"),
	)
	e := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	start := time.Now()
	added, err := e.p.Check(context.Background(), e.feed)
	if err != nil || added != 1 {
		t.Fatalf("Check = %d, %v; want the one ordinary item", added, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("the poll took %v", d)
	}
}
