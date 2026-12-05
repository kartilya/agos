package api

import (
	"strconv"
	"strings"
	"testing"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/state"
)

func TestAFailedGrabIsWaitingForYouUntilDismissed(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	showID, _ := e.db.CreateShow(db.ShowRow{Name: "Severance", Spec: "{}", Enabled: true, Created: 1})
	failed, _ := e.db.AddGrab(db.Grab{ShowID: showID, Title: "Severance.S03E06.2160p.WEB-DL.H.265-GRP", State: "failed",
		Reason: "The torrent link didn't answer.", At: e.clock.Now().Unix() - 60, Tries: 4})
	e.db.AddGrab(db.Grab{ShowID: showID, Title: "Other.S01E01", State: "retry", Tries: 1})

	var got []attention.Item
	for _, it := range e.home().Attention {
		if it.Kind == attention.KindGrab {
			got = append(got, it)
		}
	}
	if len(got) != 1 {
		t.Fatalf("grab items = %+v", got)
	}
	it := got[0]
	if it.Name != "Severance S03E06" || it.Reason != "The torrent link didn't answer." || it.Since != e.clock.Now().Unix()-60 ||
		len(it.Actions) != 1 || it.Actions[0] != "dismissGrab" ||
		it.Grab == nil || it.Grab.ID != failed || it.Grab.ShowID != showID || it.Grab.Show != "Severance" {
		t.Fatalf("item = %+v grab=%+v", it, it.Grab)
	}

	if r := e.do("DELETE", "/api/grabs/"+strconv.Itoa(int(failed)), nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.body)
	}
	for _, it := range e.home().Attention {
		if it.Kind == attention.KindGrab {
			t.Fatalf("still waiting: %+v", it)
		}
	}
	// The row is kept, so the engine knows not to try that copy again.
	if g, ok, err := e.db.GetGrab(failed); err != nil || !ok || g.State != "dismissed" {
		t.Fatalf("after dismissing: %+v %v %v", g, ok, err)
	}
}

func TestDismissingRefusesWhatIsNotAFailedGrab(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	ok, _ := e.db.AddGrab(db.Grab{Title: "A", State: "grabbed"})
	if r := e.do("DELETE", "/api/grabs/"+strconv.Itoa(int(ok)), nil); r.status != 409 || r.errText(t) != "Only a failed grab can be dismissed." {
		t.Fatalf("grabbed: %d %s", r.status, r.body)
	}
	if r := e.do("DELETE", "/api/grabs/999", nil); r.status != 404 {
		t.Errorf("unknown: %d", r.status)
	}
	if r := e.do("DELETE", "/api/grabs/abc", nil); r.status != 404 {
		t.Errorf("not a number: %d", r.status)
	}
	if r := e.do("DELETE", "/api/grabs/"+strconv.Itoa(int(ok)), nil, anon()); r.status != 401 {
		t.Errorf("anonymous: %d", r.status)
	}
}

func TestGrabRanksAfterRule(t *testing.T) {
	items := attention.Items(state.Snapshot{}, nil, nil, attention.Settings{}, []attention.Item{
		{Kind: attention.KindGrab, Name: "G", Actions: []string{}},
		{Kind: attention.KindRule, Name: "R", Actions: []string{}},
	}, 10)
	if len(items) != 2 || items[0].Kind != attention.KindRule {
		t.Fatalf("%+v", items)
	}
}

func TestAShowListsWhatItGrabbedNewestFirstAPageAtATime(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	show, _ := e.db.CreateShow(db.ShowRow{Name: "Severance", Spec: `{"match":{"mode":"contains","words":["severance"]}}`, Enabled: true, Created: 1})
	other, _ := e.db.CreateShow(db.ShowRow{Name: "Other", Spec: "{}", Enabled: true, Created: 1})
	for i := 1; i <= 17; i++ {
		e.db.AddGrab(db.Grab{ShowID: show, Title: "Severance.S01E" + strconv.Itoa(100 + i)[1:] + ".1080p.WEB.h264-GRP", State: "grabbed",
			Source: "agos", At: int64(1000 + i), Link: "https://tracker.example/dl?passkey=SECRET" + strconv.Itoa(i)})
	}
	e.db.AddGrab(db.Grab{ShowID: show, Title: "Severance.S02E01.1080p.WEB.h264-GRP", State: "failed", Reason: "The torrent link didn't answer.", Source: "agos", At: 5000})
	e.db.AddGrab(db.Grab{ShowID: other, Title: "Other.S01E01.1080p.WEB.h264-GRP", State: "grabbed", Source: "agos", At: 6000})
	e.db.AddGrab(db.Grab{Episode: "severance|s00e01", State: "grabbed", Source: "rutorrent", At: 10})
	e.db.AddGrab(db.Grab{Episode: "the bear|s01e01", State: "grabbed", Source: "rutorrent", At: 11})

	type page struct {
		Total, Page, Pages, Per int
		Grabs                   []grabRow
	}
	var p1, p2, far page
	r := e.do("GET", "/api/shows/"+strconv.Itoa(int(show))+"/grabs", nil)
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if strings.Contains(string(r.body), "SECRET") || strings.Contains(string(r.body), `"link"`) {
		t.Fatalf("a grab's link left the server: %s", r.body)
	}
	r.json(t, &p1)
	if p1.Total != 19 || p1.Pages != 2 || p1.Page != 1 || p1.Per != grabsPerPage || len(p1.Grabs) != grabsPerPage {
		t.Fatalf("page 1 = %+v", p1)
	}
	if g := p1.Grabs[0]; g.Name != "Severance S02E01" || g.State != "failed" || g.Reason == "" {
		t.Errorf("newest = %+v", g)
	}
	if g := p1.Grabs[1]; g.Name != "Severance S01E17" || g.State != "grabbed" || g.Hash != "" {
		t.Errorf("second = %+v", g)
	}
	e.do("GET", "/api/shows/"+strconv.Itoa(int(show))+"/grabs?page=2", nil).json(t, &p2)
	if len(p2.Grabs) != 9 || p2.Page != 2 {
		t.Fatalf("page 2 = %+v", p2)
	}
	if g := p2.Grabs[8]; g.Source != "rutorrent" || g.Name != "Severance" || g.Title != "" {
		t.Errorf("imported history = %+v", g)
	}
	e.do("GET", "/api/shows/"+strconv.Itoa(int(show))+"/grabs?page=99", nil).json(t, &far)
	if far.Page != 2 {
		t.Errorf("a page past the end = %d, want the last", far.Page)
	}
	if r := e.do("GET", "/api/shows/999/grabs", nil); r.status != 404 {
		t.Errorf("unknown show: %d", r.status)
	}
	if r := e.do("GET", "/api/shows/"+strconv.Itoa(int(show))+"/grabs", nil, anon()); r.status != 401 {
		t.Errorf("anonymous: %d", r.status)
	}
}
