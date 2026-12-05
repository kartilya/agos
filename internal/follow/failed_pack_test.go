package follow

import (
	"context"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

// failPack lists pack, makes every fetch of it fail and ticks until the
// engine gives up on it (four tries, 60/300/900 s apart).
func failPack(t *testing.T, r *rig, e *Engine, pack string) {
	t.Helper()
	r.list(pack)
	r.setStatus(pack, 500)
	for _, wait := range []time.Duration{0, time.Minute, 5 * time.Minute, 15 * time.Minute} {
		r.clk.Advance(wait)
		e.Tick(context.Background())
	}
	gs, err := r.db.Grabs(r.showID)
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 1 || gs[0].State != "failed" {
		t.Fatalf("the pack's grab = %+v, want one failed row", gs)
	}
}

func TestAPackGivenUpOnLetsItsSeasonsEpisodesThrough(t *testing.T) {
	r := newRig(t)
	r.follow("Harbour Lights", func(s *Show) { s.Wait = 0 })
	e := r.engine()
	failPack(t, r, e, "Harbour.Lights.S02.1080p.WEB-DL-GRP")

	ep := "Harbour.Lights.S02E05.1080p.WEB-DL-GRP"
	r.list(ep)
	r.clk.Advance(time.Hour)
	e.Tick(context.Background())
	if r.asks(ep) == 0 {
		t.Fatal("the episode was never asked for: the dead pack still holds its season")
	}
}

func TestAnotherPackOfTheSeasonIsTakenAfterOneIsGivenUpOn(t *testing.T) {
	r := newRig(t)
	r.follow("Harbour Lights", func(s *Show) { s.Wait = 0 })
	e := r.engine()
	failPack(t, r, e, "Harbour.Lights.S02.1080p.WEB-DL-GRP")

	other := "Harbour.Lights.S02.1080p.BluRay.x264-OTHER"
	r.list(other)
	r.clk.Advance(time.Hour)
	e.Tick(context.Background())
	if r.asks(other) == 0 {
		t.Fatal("the second pack of the season was never asked for")
	}
}

func TestEpisodesWaitWhileAPackGrabIsRetried(t *testing.T) {
	r := newRig(t)
	r.follow("Harbour Lights", func(s *Show) { s.Wait = 0 })
	e := r.engine()
	pack := "Harbour.Lights.S02.1080p.WEB-DL-GRP"
	r.list(pack)
	r.setStatus(pack, 500)
	e.Tick(context.Background()) // first failure: retry
	ep := "Harbour.Lights.S02E05.1080p.WEB-DL-GRP"
	r.list(ep)
	r.clk.Advance(10 * time.Second) // still backing off
	e.Tick(context.Background())
	if n := r.asks(ep); n != 0 {
		t.Fatalf("the episode was asked for %d times while its pack is being retried", n)
	}
}

// The preview and the Waiting count read BuildInputs and Decide, as the
// engine does: a pack given up on is not shown as a grab, and its season's
// episodes are decided as if it were not there.
func TestBuildInputsLeavesOutAPackGivenUpOn(t *testing.T) {
	s := packShow(nil)
	s.Since = 0
	pack := "Harbour.Lights.S02.1080p.WEB-DL-GRP"
	ep := "Harbour.Lights.S02E05.1080p.WEB-DL-GRP"
	stored := []db.FeedItem{
		{ID: 1, FeedID: 1, Title: pack, Link: "l1", Seen: 5000, Published: 5000, Key: release.Parse(pack).Key, Episode: release.Parse(pack).Unit()},
		{ID: 2, FeedID: 1, Title: ep, Link: "l2", Seen: 5000, Published: 5000, Key: release.Parse(ep).Key, Episode: release.Parse(ep).Unit()},
	}
	for _, st := range []string{"failed", "retry"} {
		grabs := []db.Grab{{ShowID: 7, ItemID: 1, Episode: release.Parse(pack).Unit(), Link: "l1", State: st, Tries: 4}}
		in := BuildInputs(s, 7, stored, grabs, 5060)
		got := map[int64]string{}
		for _, d := range Decide(s, in.Items, in.Had, nil, 5060) {
			got[d.ItemID] = d.Do
		}
		switch st {
		case "failed":
			if _, ok := got[1]; ok || got[2] != "grab" {
				t.Errorf("failed pack: decisions %v, want the pack left out and the episode grabbed", got)
			}
			if in.FailedEp[release.Parse(pack).Unit()] {
				t.Error("a failed pack keeps the other packs of its season away")
			}
		case "retry":
			if got[1] != "grab" || got[2] != "skip" {
				t.Errorf("retried pack: decisions %v, want the pack taken and the episode skipped", got)
			}
		}
	}
}

// A grab row's unit is read from its title, not trusted as stored: a failed
// row for a season's extras, stored as the season's pack by an older parser,
// doesn't keep the real pack away.
func TestAStaleUnitOnAFailedGrabDoesNotRefuseTheSeasonsPack(t *testing.T) {
	r := newRig(t)
	r.follow("Harbour Lights", func(s *Show) { s.Wait = 0; s.Kind = "any" })
	e := r.engine()
	ex := "Harbour.Lights.S02.Extras.1080p.BluRay-GRP"
	r.list(ex)
	items, _ := r.db.FeedItems(nil, 0)
	if _, err := r.db.AddGrab(db.Grab{ShowID: r.showID, Episode: "harbour lights|s02", ItemID: items[0].ID, Title: ex,
		Link: items[0].Link, At: r.clk.Now().Unix(), State: "failed", Tries: 4, Source: "agos"}); err != nil {
		t.Fatal(err)
	}
	pack := "Harbour.Lights.S02.1080p.WEB-DL-GRP"
	r.list(pack)
	r.list("Harbour.Lights.S02E05.1080p.WEB-DL-GRP")
	r.clk.Advance(time.Hour)
	e.Tick(context.Background())
	if r.asks(pack) == 0 {
		t.Fatal("the season's pack was refused because of the extras' stale unit")
	}
}

// A held row's unit comes from its title too.
func TestAStaleUnitOnAHeldGrabIsReadFromItsTitle(t *testing.T) {
	s := packShow(nil)
	ex := "Harbour.Lights.S02.Extras.1080p.BluRay-GRP"
	grabs := []db.Grab{{ShowID: 7, Episode: "harbour lights|s02", Title: ex, Link: "lx", State: "grabbed", Source: "agos"}}
	in := BuildInputs(s, 7, nil, grabs, 5060)
	if len(in.Had) != 1 || in.Had[0].Episode == "harbour lights|s02" {
		t.Errorf("had = %+v, want the extras' own unit", in.Had)
	}
}

// A dismissed copy is left out by its link too: a listing pruned from the
// feed's stored items and seen again comes back under a new ID.
func TestBuildInputsLeavesOutADismissedCopyEvenUnderANewItemID(t *testing.T) {
	s := packShow(nil)
	s.Since = 0
	gone := "Harbour.Lights.S02E05.1080p.WEB.H264-GRP"
	other := "Harbour.Lights.S02E05.1080p.WEB-DL.H.264-OTHER"
	stored := []db.FeedItem{
		{ID: 9, FeedID: 1, Title: gone, Link: "l1", Seen: 5000, Published: 5000, Key: release.Parse(gone).Key, Episode: release.Parse(gone).Unit()},
		{ID: 2, FeedID: 1, Title: other, Link: "l2", Seen: 5000, Published: 5000, Key: release.Parse(other).Key, Episode: release.Parse(other).Unit()},
	}
	grabs := []db.Grab{{ShowID: 7, ItemID: 1, Title: gone, Episode: release.Parse(gone).Unit(), Link: "l1", State: "dismissed", Tries: 4}}
	in := BuildInputs(s, 7, stored, grabs, 5060)
	if len(in.Items) != 1 || in.Items[0].ID != 2 {
		t.Fatalf("items = %+v, want only the other copy", in.Items)
	}
	if len(in.FailedEp) != 0 || len(in.FailedItem) != 0 {
		t.Errorf("a dismissed copy still blocks its episode: %v %v", in.FailedEp, in.FailedItem)
	}
}
