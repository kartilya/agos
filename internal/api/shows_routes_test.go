package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

func dbFeed(name, url string) db.Feed {
	return db.Feed{Name: name, URL: url, Enabled: true, Every: 300, Created: 1}
}

func spec(words string, mod func(map[string]any)) map[string]any {
	m := map[string]any{"match": map[string]any{"mode": "is", "words": strings.Fields(words)},
		"copies": "best", "wait": 21600, "from": "everything", "later": "ignore"}
	if mod != nil {
		mod(m)
	}
	return m
}

func (e *env) storeItem(feedID int64, title string) {
	e.t.Helper()
	r := release.Parse(title)
	_, err := e.db.AddFeedItems([]db.FeedItem{{FeedID: feedID, GUID: title, Title: title, Link: "http://x.example/SECRETKEY/" + title,
		Seen: clockNow, Published: clockNow, Key: r.Key, Episode: r.Unit()}})
	if err != nil {
		e.t.Fatal(err)
	}
	if r.Kind() == "episode" && r.Resolution != "" {
		e.db.NoteSeriesBest(r.Key, r.EpisodeKey(), r.Title, r.Resolution, r.HDR, clockNow)
	}
}

func TestShowRoutes(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/SECRETKEY"))
	e.storeItem(fid, cpDV)
	e.storeItem(fid, "Severance.S03E07.1080p.WEB-DL-GRP") // waits for the usual 2160p DV.HDR
	r := e.do("POST", "/api/shows", map[string]any{"name": "Severance", "enabled": true, "spec": spec("severance", func(m map[string]any) { m["since"] = 5 })})
	var s showBody
	r.json(t, &s)
	if r.status != 201 || s.ID == 0 || s.Name != "Severance" || !s.Enabled || s.Spec.Since != clockNow ||
		s.Text != "Get the best copy of every Severance episode on your feeds, waiting up to 6 hours for a better one." ||
		s.Usual != "2160p DV.HDR" || s.Last != nil || s.Waiting != 1 || s.Grabs != 0 || s.Problem != "" || s.Titles != 1 {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	// Duplicate name, any case.
	if r := e.do("POST", "/api/shows", map[string]any{"name": "SEVERANCE", "enabled": true, "spec": spec("severance", nil)}); r.status != 409 ||
		r.errText(t) != `There is already a show called "SEVERANCE".` {
		t.Errorf("dup: %d %s", r.status, r.body)
	}
	for name, body := range map[string]map[string]any{
		"no name":      {"name": " ", "spec": spec("x", nil)},
		"long name":    {"name": strings.Repeat("a", 81), "spec": spec("x", nil)},
		"no words":     {"name": "N", "spec": spec("", nil)},
		"bad quality":  {"name": "N", "spec": spec("x", func(m map[string]any) { m["quality"] = []string{"4k"} })},
		"bad label":    {"name": "N", "spec": spec("x", func(m map[string]any) { m["label"] = "a,b" })},
		"unknown spec": {"name": "N", "spec": spec("x", func(m map[string]any) { m["bogus"] = 1 })},
	} {
		if r := e.do("POST", "/api/shows", body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if r := e.do("POST", "/api/shows", map[string]any{"name": "N", "spec": spec("x", func(m map[string]any) { m["feeds"] = []int64{999} })}); r.status != 422 ||
		r.errText(t) != "That feed no longer exists." {
		t.Errorf("missing feed: %d %s", r.status, r.body)
	}

	// Update: Since is kept unless From changes.
	e.clock.Advance(1000 * time.Second)
	up := map[string]any{"name": "Severance 2", "enabled": false, "spec": spec("severance", func(m map[string]any) { m["wait"] = 0 })}
	r = e.do("PUT", "/api/shows/"+formatInt(s.ID), up)
	r.json(t, &s)
	if r.status != 200 || s.Name != "Severance 2" || s.Enabled || s.Spec.Since != clockNow || s.Waiting != 0 {
		t.Fatalf("put: %d %s", r.status, r.body)
	}
	up["spec"] = spec("severance", func(m map[string]any) { m["from"] = "next" })
	r = e.do("PUT", "/api/shows/"+formatInt(s.ID), up)
	r.json(t, &s)
	if s.Spec.Since != clockNow+1000 {
		t.Errorf("since after From changed: %d", s.Spec.Since)
	}
	if r := e.do("PUT", "/api/shows/999", up); r.status != 404 {
		t.Errorf("put unknown: %d", r.status)
	}
	// Renaming a show to its own name is fine; to another's is not.
	e.do("POST", "/api/shows", map[string]any{"name": "Other", "enabled": true, "spec": spec("other", nil)})
	up["name"] = "other"
	if r := e.do("PUT", "/api/shows/"+formatInt(s.ID), up); r.status != 409 {
		t.Errorf("rename onto another: %d", r.status)
	}

	// Bulk enable.
	var list struct{ Shows []showBody }
	if r := e.do("POST", "/api/shows/enabled", map[string]any{"ids": []int64{s.ID, 999}, "enabled": true}); r.status != 204 {
		t.Errorf("enabled: %d %s", r.status, r.body)
	}
	e.do("GET", "/api/shows", nil).json(t, &list)
	if len(list.Shows) != 2 || !list.Shows[0].Enabled {
		t.Errorf("not enabled: %+v", list.Shows)
	}
	// Delete.
	if r := e.do("DELETE", "/api/shows/"+formatInt(s.ID), nil); r.status != 204 {
		t.Errorf("delete: %d", r.status)
	}
	if r := e.do("DELETE", "/api/shows/"+formatInt(s.ID), nil); r.status != 404 {
		t.Errorf("delete again: %d", r.status)
	}
}

func TestShowBodyGrabsAndProblem(t *testing.T) {
	e, _, _ := secretEnv(t)
	var s showBody
	e.do("POST", "/api/shows", map[string]any{"name": "Severance", "enabled": true, "spec": spec("severance", nil)}).json(t, &s)
	e.db.AddGrab(db.Grab{ShowID: s.ID, Title: "old", At: 100, State: "grabbed", Source: "agos"})
	e.db.AddGrab(db.Grab{ShowID: s.ID, Title: "new", At: 200, State: "grabbed", Source: "agos"})
	e.db.AddGrab(db.Grab{ShowID: s.ID, Title: "imp", At: 300, State: "grabbed", Source: "rutorrent"})
	e.db.AddGrab(db.Grab{ShowID: s.ID, Title: "bad", At: 250, State: "failed", Reason: "The link didn't answer.", Source: "agos"})
	var list struct{ Shows []showBody }
	e.do("GET", "/api/shows", nil).json(t, &list)
	g := list.Shows[0]
	if g.Grabs != 2 || g.Last == nil || g.Last.Title != "new" || g.Last.At != 200 || g.Problem != "The link didn't answer." {
		t.Errorf("%+v", g)
	}
}

func TestShowTitlesCountIsWholeWord(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	e.storeItem(fid, "Moonshiners.S01E01.1080p.WEB-DL-GRP")
	var a, b showBody
	e.do("POST", "/api/shows", map[string]any{"name": "Moonshiner", "spec": spec("moonshiner", nil)}).json(t, &a)
	e.do("POST", "/api/shows", map[string]any{"name": "Moonshiners", "spec": spec("moonshiners", nil)}).json(t, &b)
	if a.Titles != 0 || b.Titles != 1 {
		t.Errorf("titles = %d, %d", a.Titles, b.Titles)
	}
	// Limited to the show's feeds.
	other, _ := e.db.CreateFeed(dbFeed("Other", "http://other.example/x"))
	var c showBody
	e.do("POST", "/api/shows", map[string]any{"name": "M3", "spec": spec("moonshiners", func(m map[string]any) { m["feeds"] = []int64{other} })}).json(t, &c)
	if c.Titles != 0 {
		t.Errorf("other feed: %d", c.Titles)
	}
}

func TestPreviewThreeCopies(t *testing.T) {
	e, _, logs := secretEnv(t)
	fs := newFeedServer(t, cpPlain, cpHDR, cpDV)
	r := e.do("POST", "/api/feeds", map[string]any{"name": "Main", "url": fs.url(), "every": 300})
	if r.status != 201 {
		t.Fatalf("feed: %s", r.body)
	}
	r = e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", nil)})
	var p struct {
		Text    string `json:"text"`
		Days    int    `json:"days"`
		Grabbed int    `json:"grabbed"`
		Skipped int    `json:"skipped"`
		Rows    []struct {
			Title, Do, Reason, Episode, Quality string
			At                                  int64
		} `json:"rows"`
	}
	r.json(t, &p)
	if r.status != 200 || p.Grabbed != 1 || p.Skipped != 2 || len(p.Rows) != 3 || p.Days != 1 || !strings.HasPrefix(p.Text, "Get the best copy") {
		t.Fatalf("preview: %d %s", r.status, r.body)
	}
	for _, row := range p.Rows {
		if row.Episode != "S03E06" || row.Quality == "" || row.At != clockNow {
			t.Errorf("row %+v", row)
		}
		switch row.Do {
		case "grab":
			if row.Title != cpDV || row.Quality != "2160p DV.HDR" || row.Reason != "It cannot be bettered (2160p DV.HDR)" {
				t.Errorf("grab row %+v", row)
			}
		case "skip":
			if row.Reason != "A better copy was already listed" {
				t.Errorf("skip row %+v", row)
			}
		default:
			t.Errorf("row %+v", row)
		}
	}
	if r := e.do("POST", "/api/shows/preview", map[string]any{"name": "X", "spec": spec("", nil)}); r.status != 400 {
		t.Errorf("bad spec: %d", r.status)
	}
	noSecret(t, logs, r)
}

func TestPreviewForNextPretendsFollowedAtTheOldestItem(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	e.storeItem(fid, cpDV)
	e.clock.Advance((3*86400 + 100) * time.Second)
	r := e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", func(m map[string]any) { m["from"] = "next"; m["wait"] = 0 })})
	var p struct {
		Days, Grabbed int
	}
	r.json(t, &p)
	if p.Days != 3 || p.Grabbed != 1 {
		t.Errorf("%s", r.body)
	}
}

func TestPreviewCapsAt200NewestFirst(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	for i := 1; i <= 230; i++ {
		e.storeItem(fid, fmt.Sprintf("Severance.S01E%03d.1080p.WEB-DL-GRP", i))
	}
	r := e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", func(m map[string]any) { m["wait"] = 0 })})
	var p struct {
		Grabbed int
		Rows    []struct{ Episode string }
	}
	r.json(t, &p)
	if len(p.Rows) != 200 || p.Rows[0].Episode != "S01E230" || p.Grabbed != 230 {
		t.Errorf("rows %d first %v grabbed %d", len(p.Rows), p.Rows[0], p.Grabbed)
	}
}

func TestTitlesRoute(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	e.storeItem(fid, cpDV)
	e.storeItem(fid, "Severance.S03E07.1080p.WEB-DL-GRP")
	e.storeItem(fid, "Love.Island.USA.S08E01.1080p.WEB-DL-GRP")
	type titles struct {
		Titles []struct {
			Title, Key, Usual string
			Count             int
		}
	}
	var t1 titles
	e.do("GET", "/api/shows/titles?q=", nil).json(t, &t1)
	if len(t1.Titles) != 2 || t1.Titles[0].Count != 2 || t1.Titles[0].Key != "severance" || t1.Titles[0].Usual != "2160p DV.HDR" {
		t.Errorf("empty q: %+v", t1)
	}
	var t2 titles
	e.do("GET", "/api/shows/titles?q=island+love", nil).json(t, &t2)
	if len(t2.Titles) != 1 || t2.Titles[0].Title != "Love Island USA" || t2.Titles[0].Usual != "" { // one episode: no other to learn from
		t.Errorf("q: %+v", t2)
	}
}

func TestShowRoutesNeedSignIn(t *testing.T) {
	e := newEnv(t)
	for _, p := range [][2]string{{"GET", "/api/feeds"}, {"POST", "/api/feeds"}, {"GET", "/api/shows"}, {"POST", "/api/shows/preview"}, {"GET", "/api/shows/titles"}, {"POST", "/api/shows/enabled"}} {
		if r := e.do(p[0], p[1], "{}"); r.status != 401 {
			t.Errorf("%v: %d", p, r.status)
		}
	}
}

func TestTurningANextShowOnStartsItAtThatMoment(t *testing.T) {
	e, _, _ := secretEnv(t)
	var s, season showBody
	next := spec("severance", func(m map[string]any) { m["from"] = "next" })
	e.do("POST", "/api/shows", map[string]any{"name": "Severance", "enabled": false, "spec": next}).json(t, &s)
	e.do("POST", "/api/shows", map[string]any{"name": "Other", "enabled": false,
		"spec": spec("other", func(m map[string]any) { m["from"] = "season" })}).json(t, &season)
	if s.Spec.Since != clockNow {
		t.Fatalf("since = %d", s.Spec.Since)
	}
	e.clock.Advance(1000 * time.Second)
	e.do("PUT", "/api/shows/"+formatInt(s.ID), map[string]any{"name": "Severance", "enabled": true, "spec": next}).json(t, &s)
	if !s.Enabled || s.Spec.Since != clockNow+1000 {
		t.Fatalf("on by PUT: since = %d", s.Spec.Since)
	}
	e.clock.Advance(1000 * time.Second)
	e.do("PUT", "/api/shows/"+formatInt(s.ID), map[string]any{"name": "Severance", "enabled": true, "spec": next}).json(t, &s)
	if s.Spec.Since != clockNow+1000 {
		t.Fatalf("an edit of a show that stays on moved since: %d", s.Spec.Since)
	}
	e.do("POST", "/api/shows/enabled", map[string]any{"ids": []int64{s.ID}, "enabled": false})
	e.clock.Advance(1000 * time.Second)
	if r := e.do("POST", "/api/shows/enabled", map[string]any{"ids": []int64{s.ID, season.ID}, "enabled": true}); r.status != 204 {
		t.Fatalf("enable: %d %s", r.status, r.body)
	}
	var list struct{ Shows []showBody }
	e.do("GET", "/api/shows", nil).json(t, &list)
	for _, got := range list.Shows {
		want := int64(clockNow + 3000)
		if got.ID == season.ID {
			want = clockNow // "This season" keeps its meaning
		}
		if !got.Enabled || got.Spec.Since != want {
			t.Errorf("%s: enabled %v since %d, want %d", got.Name, got.Enabled, got.Spec.Since, want)
		}
	}
}

// The usual form a series comes in is learned from its other episodes, the
// same way Decide learns it: the copies of the episode being decided never
// count as its history.
func TestUsualIsLearnedFromOtherEpisodesEverywhere(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	e.storeItem(fid, cpPlain)
	e.storeItem(fid, cpHDR)
	var s showBody
	e.do("POST", "/api/shows", map[string]any{"name": "Severance", "enabled": false, "spec": spec("severance", nil)}).json(t, &s)
	if s.Usual != "" {
		t.Errorf("show usual from the episode being decided: %q", s.Usual)
	}
	var tl struct{ Titles []struct{ Key, Usual string } }
	e.do("GET", "/api/shows/titles?q=severance", nil).json(t, &tl)
	if len(tl.Titles) != 1 || tl.Titles[0].Usual != "" {
		t.Errorf("titles usual from the episode being decided: %+v", tl)
	}
	var p struct {
		Rows []struct{ Do, Reason string }
	}
	e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", nil)}).json(t, &p)
	if len(p.Rows) != 2 {
		t.Fatalf("rows = %+v", p.Rows)
	}
	for _, row := range p.Rows {
		if row.Do != "wait" || !strings.HasPrefix(row.Reason, "Waiting until ") || !strings.HasSuffix(row.Reason, " in case a better copy is listed") {
			t.Errorf("row %+v", row)
		}
	}

	// Another episode in HDR makes HDR the usual form, everywhere.
	e.storeItem(fid, "Severance.S03E05.2160p.WEB-DL.DDP5.1.HDR.H.265-GRP")
	var list struct{ Shows []showBody }
	e.do("GET", "/api/shows", nil).json(t, &list)
	if len(list.Shows) != 1 || list.Shows[0].Usual != "2160p HDR" {
		t.Errorf("show usual: %+v", list.Shows)
	}
	e.do("GET", "/api/shows/titles?q=severance", nil).json(t, &tl)
	if len(tl.Titles) != 1 || tl.Titles[0].Usual != "2160p HDR" {
		t.Errorf("titles usual: %+v", tl)
	}
	e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", nil)}).json(t, &p)
	grabs := 0
	for _, row := range p.Rows {
		if row.Do == "grab" {
			grabs++
			if row.Reason != "The usual best copy (2160p HDR)" && row.Reason != "The only copy" {
				t.Errorf("grab row %+v", row)
			}
		}
	}
	if grabs != 2 { // E06's HDR copy and E05
		t.Errorf("rows = %+v", p.Rows)
	}
}

func TestPreviewDaysCoverTheItemsLookedAt(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	var p struct{ Days int }
	e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", nil)}).json(t, &p)
	if p.Days != 0 {
		t.Errorf("no items: days = %d", p.Days)
	}
	e.storeItem(fid, cpDV)
	e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", nil)}).json(t, &p)
	if p.Days != 1 {
		t.Errorf("items from today: days = %d", p.Days)
	}
	e.clock.Advance((5*86400 + 100) * time.Second)
	e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", nil)}).json(t, &p)
	if p.Days != 5 {
		t.Errorf("items from 5 days ago: days = %d", p.Days)
	}
}

func TestPreviewOfAShowBeingEditedCountsItsOwnGrabs(t *testing.T) {
	e, _, _ := secretEnv(t)
	fid, _ := e.db.CreateFeed(dbFeed("Main", "http://main.example/x"))
	e.storeItem(fid, cpDV)
	var s showBody
	e.do("POST", "/api/shows", map[string]any{"name": "Severance", "enabled": false, "spec": spec("severance", nil)}).json(t, &s)
	e.db.AddGrab(db.Grab{ShowID: s.ID, Episode: release.Parse(cpDV).EpisodeKey(), Link: "http://x.example/SECRETKEY/" + cpDV, At: clockNow, State: "grabbed"})
	var p struct {
		Rows []struct{ Do, Reason string }
	}
	e.do("POST", "/api/shows/preview", map[string]any{"id": s.ID, "name": "Severance", "spec": spec("severance", nil)}).json(t, &p)
	if len(p.Rows) != 1 || p.Rows[0].Do != "had" {
		t.Errorf("editing: %+v", p.Rows)
	}
	e.do("POST", "/api/shows/preview", map[string]any{"name": "Severance", "spec": spec("severance", nil)}).json(t, &p)
	if len(p.Rows) != 1 || p.Rows[0].Do != "grab" {
		t.Errorf("new show: %+v", p.Rows)
	}
}
