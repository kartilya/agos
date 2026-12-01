package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrowseAFeedAndTakeAnItemByHand(t *testing.T) {
	e, _, logs := secretEnv(t)
	other := "Other.Show.S01E01.1080p.WEB.h264-GRP"
	data, hash := makeTorrent(cpPlain, 20)
	var site *httptest.Server
	site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SECRETKEY/rss":
			w.Write([]byte(feedXML(site.URL, cpPlain, other)))
		case "/SECRETKEY/dl/0.torrent":
			w.Write(data)
		default: // the other item's link answers with no torrent
			http.NotFound(w, r)
		}
	}))
	defer site.Close()

	var rs []*resp
	r := e.do("POST", "/api/feeds", map[string]any{"name": "Main", "url": site.URL + "/SECRETKEY/rss", "label": "TV", "every": 300})
	var f feedBody
	r.json(t, &f)
	if r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	type listing struct {
		Items []feedItemBody
		Total int
	}
	items := func(q string) listing {
		t.Helper()
		r := e.do("GET", fmt.Sprintf("/api/feeds/%d/items?q=%s", f.ID, q), nil)
		rs = append(rs, r)
		var l listing
		r.json(t, &l)
		if r.status != 200 {
			t.Fatalf("items %q: %d %s", q, r.status, r.body)
		}
		return l
	}
	all := items("")
	if all.Total != 2 || len(all.Items) != 2 || all.Items[0].Title != other || all.Items[1].Title != cpPlain ||
		all.Items[0].At == 0 || all.Items[0].Taken || all.Items[1].Taken {
		t.Fatalf("every item, newest first: %+v", all)
	}
	if l := items("severance+2160P"); l.Total != 1 || len(l.Items) != 1 || l.Items[0].Title != cpPlain {
		t.Errorf("a search on two words: %+v", l)
	}
	if l := items("%25"); l.Total != 0 || len(l.Items) != 0 {
		t.Errorf("a percent sign is a character, not a wildcard: %+v", l)
	}
	if r := e.do("GET", "/api/feeds/999/items", nil); r.status != 404 {
		t.Errorf("no such feed: %d", r.status)
	}

	take := func(id int64) (*resp, map[string]string) {
		r := e.do("POST", fmt.Sprintf("/api/feed-items/%d/grab", id), map[string]any{})
		rs = append(rs, r)
		var got map[string]string
		if r.status == 200 {
			r.json(t, &got)
		}
		return r, got
	}
	r, got := take(all.Items[1].ID)
	if r.status != 200 || got["outcome"] != "added" || got["hash"] != hash {
		t.Fatalf("take: %d %s", r.status, r.body)
	}
	if l := e.waitLoads(1); len(l) != 1 || string(l[0].Data) != string(data) || !strings.Contains(strings.Join(l[0].Extras, " "), "TV") {
		t.Errorf("loads: %+v", l)
	}
	grabs, _ := e.db.AllGrabs()
	if len(grabs) != 1 || grabs[0].Source != "manual" || grabs[0].ShowID != 0 || grabs[0].State != "grabbed" ||
		!strings.EqualFold(grabs[0].Hash, hash) || grabs[0].Title != cpPlain || grabs[0].Episode == "" || grabs[0].ItemID != all.Items[1].ID {
		t.Errorf("the grab on record: %+v", grabs)
	}
	if a := e.activity("grabbed"); len(a) != 1 || a[0].Name != cpPlain || a[0].Detail != "Main · picked by hand" {
		t.Errorf("activity: %+v", a)
	}
	if l := items(""); !l.Items[1].Taken || l.Items[0].Taken {
		t.Errorf("the taken item says so: %+v", l)
	}
	// Again: nothing new is loaded or recorded.
	if r, got := take(all.Items[1].ID); r.status != 200 || got["outcome"] != "already_here" {
		t.Errorf("take twice: %d %s", r.status, r.body)
	}
	if grabs, _ := e.db.AllGrabs(); len(grabs) != 1 {
		t.Errorf("grabs after a second take: %d", len(grabs))
	}
	// A link that gives no torrent: a plain reason, nothing recorded.
	if r, _ := take(all.Items[0].ID); r.status != 422 || r.errText(t) != "Couldn't download the link" {
		t.Errorf("a dead link: %d %s", r.status, r.body)
	}
	if grabs, _ := e.db.AllGrabs(); len(grabs) != 1 {
		t.Errorf("grabs after a failed take: %d", len(grabs))
	}
	if r, _ := take(99999); r.status != 404 {
		t.Errorf("no such item: %d", r.status)
	}
	noSecret(t, logs, rs...)
}
