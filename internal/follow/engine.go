package follow

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/db"
)

const (
	// alreadyIn and grabbedBefore are the notes for rtorrent; the others name
	// the client (see the *Text functions).
	alreadyIn     = "Already in rtorrent"
	grabbedBefore = "Grabbed before, and since removed from rtorrent"
	itemWindow    = 90 * 24 * 3600 // feed items older than this are not looked at
	bestWindow    = 400 * 24 * 3600
	tickEvery     = 60 * time.Second
	maxTries      = 4
)

func alreadyInText(name string) string     { return "Already in " + name }
func grabbedBeforeText(name string) string { return "Grabbed before, and since removed from " + name }
func cantReachText(name string) string     { return "Couldn't reach " + name }

// clientName is what the torrent client is called in a note.
func (e *Engine) clientName() string {
	if e.Add == nil {
		return "rtorrent"
	}
	return e.Add.ClientName()
}

// retryAfter is how long to wait after the 1st, 2nd and 3rd failure.
var retryAfter = []int64{60, 300, 900}

// Engine grabs what Decide says to grab, for every enabled show.
type Engine struct {
	DB  *db.DB
	Add *adder.Adder // the one the API uses, so the recent-add claim covers both
	Now func() time.Time
	Log *slog.Logger // optional

	mu sync.Mutex // ticks never overlap
}

// Kicker returns a function that asks for a tick without ever blocking, and the
// channel Run listens on.
func Kicker() (kick func(), ch <-chan struct{}) {
	c := make(chan struct{}, 1)
	return func() {
		select {
		case c <- struct{}{}:
		default:
		}
	}, c
}

func (e *Engine) log() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Run ticks on each kick and every minute, so a wait window closes on time,
// until ctx ends.
func (e *Engine) Run(ctx context.Context, kick <-chan struct{}) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		e.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-kick:
		case <-t.C:
		}
	}
}

// Tick looks at every enabled show once and returns how many torrents it
// grabbed (a torrent rtorrent already held counts).
func (e *Engine) Tick(ctx context.Context) (grabbed int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now().Unix()
	shows, err := e.DB.ListShows()
	if err != nil {
		e.log().Error("listing shows", "err", err)
		return 0
	}
	feedList, err := e.DB.ListFeeds()
	if err != nil {
		e.log().Error("listing feeds", "err", err)
		return 0
	}
	feedLabel := map[int64]string{}
	for _, f := range feedList {
		feedLabel[f.ID] = f.Label
	}
	allGrabs, err := e.DB.AllGrabs()
	if err != nil {
		e.log().Error("listing grabs", "err", err)
		return 0
	}
	best, err := e.DB.SeriesBest(now - bestWindow)
	if err != nil {
		e.log().Error("reading the usual best copies", "err", err)
		return 0
	}
	bestByKey := BestMap(best)
	series, err := LoadSeries(e.DB)
	if err != nil {
		e.log().Error("reading series", "err", err)
		return 0
	}

	for _, row := range shows {
		if ctx.Err() != nil {
			return grabbed
		}
		if !row.Enabled {
			continue
		}
		var s Show
		if err := json.Unmarshal([]byte(row.Spec), &s); err != nil {
			e.log().Error("reading a show", "id", row.ID, "err", err)
			continue
		}
		grabbed += e.tickShow(ctx, row, s, series, feedLabel, allGrabs, bestByKey, now)
	}
	return grabbed
}

func (e *Engine) tickShow(ctx context.Context, row db.ShowRow, s Show, series *Series, feedLabel map[int64]string,
	allGrabs []db.Grab, best map[string]Best, now int64) int {
	stored, _, err := series.Items(e.DB, s, now-itemWindow)
	if err != nil {
		e.log().Error("reading feed items", "show", row.ID, "err", err)
		return 0
	}
	in := BuildInputs(s, row.ID, stored, allGrabs, now)
	items, feedOf, had := in.Items, in.FeedOf, in.Had // Decide gives one grab per unit (all, with "every")
	failedItem, failedEp, retry := in.FailedItem, in.FailedEp, in.Retry
	byID := map[int64]Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if len(items) == 0 {
		return 0
	}

	n := 0
	for _, d := range Decide(s, items, had, best, now) {
		if d.Do != "grab" || ctx.Err() != nil {
			continue
		}
		it := byID[d.ItemID]
		ep := s.UnitOf(it.R)
		// A failed copy keeps the other copies of its unit away, except
		// with "every copy", where each copy stands on its own.
		if failedItem[it.ID] || (ep != "" && failedEp[ep] && s.copies() != "every") {
			continue
		}
		prev, retrying := retry[it.ID]
		if retrying && now < prev.At+backoff(prev.Tries) {
			continue
		}
		// The tick read the show once; it may have been paused, edited or
		// deleted since. Then grab nothing more for it: the next tick decides
		// with what is stored now.
		if !e.unchanged(row) {
			return n
		}
		label := s.Label
		if label == "" {
			label = feedLabel[feedOf[it.ID]]
		}
		if e.grab(ctx, row, s, it, d, label, prev, retrying, now) {
			n++
		}
	}
	return n
}

// unchanged reports whether the show is still stored, on, and as the tick
// read it.
func (e *Engine) unchanged(row db.ShowRow) bool {
	cur, ok, err := e.DB.GetShow(row.ID)
	if err != nil {
		e.log().Error("reading a show", "id", row.ID, "err", err)
		return false
	}
	return ok && cur.Enabled && cur.Spec == row.Spec
}

// backoff is the wait before trying again after tries failures.
func backoff(tries int) int64 {
	if tries < 1 {
		return 0
	}
	if tries > len(retryAfter) {
		tries = len(retryAfter)
	}
	return retryAfter[tries-1]
}

// grab fetches and adds one item and records the outcome. It reports whether
// the torrent ended up grabbed.
func (e *Engine) grab(ctx context.Context, row db.ShowRow, s Show, it Item, d Decision, label string,
	prev db.Grab, retrying bool, now int64) bool {
	g := db.Grab{ShowID: row.ID, Episode: s.UnitOf(it.R), ItemID: it.ID, Link: it.Link, Title: it.Title, At: now, Source: "agos"}
	if retrying {
		g.ID, g.Tries = prev.ID, prev.Tries
	}
	data, name, hash, err := e.Add.Fetch(ctx, it.Link)
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		e.fail(g, row, err.Error(), now)
		return false
	}
	g.Hash = hash
	// A grabbed row (this show's or another's, or ruTorrent's history) holding
	// the hash means it was loaded once: never load it again. Only a row that
	// really loaded counts, and rtorrent says whether it is still there.
	if known, kerr := e.DB.KnownHashes([]string{hash}); kerr != nil {
		e.log().Error("reading known hashes", "show", row.ID, "err", kerr)
		return false
	} else if known[hash] {
		present, perr := e.Add.Present(ctx, hash)
		if perr != nil {
			if ctx.Err() != nil {
				return false
			}
			e.fail(g, row, cantReachText(e.clientName()), now)
			return false
		}
		g.State, g.Reason = "grabbed", alreadyInText(e.clientName())
		if !present {
			g.Reason = grabbedBeforeText(e.clientName())
		}
		e.save(g)
		return true
	}
	res := e.Add.Add(ctx, data, name, hash, true, label, "Followed show: "+row.Name)
	switch res.Outcome {
	case adder.Added:
		g.State, g.Reason = "grabbed", d.Reason
		e.save(g)
		e.DB.AddActivity(db.Activity{Kind: "grabbed", Hash: hash, Name: it.Title, Detail: row.Name + " · " + lowerFirst(d.Reason)})
		return true
	case adder.AlreadyHere:
		g.State, g.Reason = "grabbed", alreadyInText(e.clientName())
		e.save(g)
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	e.fail(g, row, res.Reason, now)
	return false
}

func (e *Engine) fail(g db.Grab, row db.ShowRow, reason string, now int64) {
	g.Tries++
	g.Reason = reason
	g.State = "retry"
	if g.Tries >= maxTries {
		g.State = "failed"
		e.DB.AddActivity(db.Activity{Kind: "grab_failed", Name: g.Title, Detail: row.Name + " · " + reason})
	}
	e.save(g)
}

func (e *Engine) save(g db.Grab) {
	var err error
	if g.ID != 0 {
		err = e.DB.UpdateGrab(g)
	} else {
		_, err = e.DB.AddGrab(g)
	}
	if err != nil {
		e.log().Error("recording a grab", "show", g.ShowID, "state", g.State, "err", fmt.Sprint(strings.TrimSpace(err.Error())))
	}
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
