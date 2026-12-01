package follow

import (
	"context"
	"testing"
	"time"

	"getagos.app/agos/internal/release"
)

// A follow is a standing name match for any kind of release: the best copy of
// a film once its window closes, and each version of an app.
func TestAFollowTakesFilmsAndAppsAlike(t *testing.T) {
	r := newRig(t)
	r.follow("Odyssey", func(s *Show) { s.Kind = KindAny; s.Match.Mode = "contains" })
	e := r.engine()
	ctx := context.Background()
	r.post("The.Odyssey.2026.2160p.WEB-DL.DDP5.1.H.265-GRP")
	hdrHash := r.post("The.Odyssey.2026.2160p.HDR.WEB-DL.DDP5.1.H.265-GRP")
	v1 := r.post("Odyssey.Reader.v3.1.2.macOS-GRP")
	r.poll()
	// The app has nothing to rank and is taken at once; the film waits.
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d inside the window, want the app", n)
	}
	r.clk.Advance(6*time.Hour + time.Minute)
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d when the window closed, want the film", n)
	}
	for _, h := range []string{hdrHash, v1} {
		if _, ok := r.fake.Torrent(h); !ok {
			t.Errorf("%s not loaded", h)
		}
	}
	gs, _ := r.db.Grabs(r.showID)
	units := map[string]bool{}
	for _, g := range gs {
		units[g.Episode] = true
	}
	if !units["the odyssey 2026|film"] || !units["odyssey reader|release odyssey reader v3 1 2"] {
		t.Errorf("grab units = %v", units)
	}
	// A re-listing of the film and the app takes nothing; a new version does.
	r.post("The.Odyssey.2026.2160p.DV.HDR.WEB-DL.DDP5.1.H.265-OTHER")
	r.post("Odyssey.Reader.v3.1.2.macOS-GRP.") // the same name, another guid
	v2 := r.post("Odyssey.Reader.v3.1.3.macOS-GRP")
	r.poll()
	r.clk.Advance(6*time.Hour + time.Minute)
	if n := e.Tick(ctx); n != 1 {
		t.Fatalf("grabbed %d after the re-listing, want the new version only", n)
	}
	if _, ok := r.fake.Torrent(v2); !ok {
		t.Error("the new version was not loaded")
	}
}

// A release with nothing to rank (an app, a book) has no better copy to wait
// for: the first listed is taken at once, whatever the wait.
func TestAReleaseWithNothingToRankDoesNotWait(t *testing.T) {
	s := Show{Kind: KindAny, Match: Match{Mode: "starts", Words: []string{"odyssey", "reader"}}, Copies: "best", Wait: 21600, From: "everything", Later: "ignore"}
	items := []Item{
		{ID: 1, Title: "Odyssey.Reader.v3.1.2.macOS-GRP", Link: "a", Seen: 1000, R: release.Parse("Odyssey.Reader.v3.1.2.macOS-GRP")},
		{ID: 2, Title: "Odyssey.Reader.v3.1.2.Windows-OTHER", Link: "b", Seen: 1010, R: release.Parse("Odyssey.Reader.v3.1.2.Windows-OTHER")},
	}
	got := Decide(s, items, nil, nil, 1060)
	if len(got) != 2 || got[0].Do != "grab" || got[1].Do != "skip" || got[1].Reason != "Another copy was taken first" {
		t.Errorf("decisions = %+v", got)
	}
	// A film still waits for a better copy.
	film := Item{ID: 3, Title: "The.Odyssey.2026.1080p.WEB-DL-GRP", Link: "c", Seen: 1000, R: release.Parse("The.Odyssey.2026.1080p.WEB-DL-GRP")}
	s.Match.Words = []string{"the", "odyssey"}
	if got := Decide(s, []Item{film}, nil, nil, 1060); len(got) != 1 || got[0].Do != "wait" {
		t.Errorf("film = %+v", got)
	}
}
