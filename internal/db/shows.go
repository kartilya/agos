package db

import (
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"getagos.app/agos/internal/release"
)

// A series' usual best copy is remembered for this long after it was last seen.
const bestWindow = 400 * 24 * 3600

// Feed is an RSS or Atom feed. URL carries a passkey: the API masks it and
// nothing logs it.
type Feed struct {
	ID      int64
	Name    string
	URL     string
	Label   string
	Every   int // seconds between checks
	Enabled bool
	Checked int64 // last check, 0 = never
	OK      int64 // last check that worked, 0 = never
	Error   string
	Created int64
}

// FeedItem is one entry seen on a feed. Key is release.Release.Key and Episode
// is release.Release.Unit() (an episode key for an episode, a film or release
// unit otherwise), both filled when it is stored.
type FeedItem struct {
	ID, FeedID int64
	GUID       string
	Title      string
	Link       string // secret, like the feed address
	Published  int64  // the feed's date for it; 0 when it gave none, Backlog when it gave none on the feed's first poll
	Seen       int64
	Key        string
	Episode    string
}

// Backlog is the Published of an undated item stored by its feed's first
// poll: it was listed some time before Agos knew the feed, so it is never new.
const Backlog = -1

// ShowRow is a followed show. Spec is the JSON of follow.Show; Source is ""
// or "rutorrent". Problem says why Agos paused it, "" when it did not.
type ShowRow struct {
	ID      int64
	Name    string
	Spec    string
	Enabled bool
	Created int64
	Source  string
	Problem string
}

// Grab is one torrent taken (or tried) for a show. State is "grabbed",
// "failed", "retry" or "dismissed" (a failed one the user let go: that copy is
// never tried again); Source is "agos" (a follow took it), "rutorrent" (its
// imported history) or "manual" (picked from a feed by hand, ShowID 0).
type Grab struct {
	ID, ShowID int64
	Episode    string
	ItemID     int64
	Link       string
	Hash       string
	Title      string
	At         int64
	State      string
	Tries      int
	Reason     string
	Source     string
}

// TitleCount is one series in the stored feed items: its key, a display title
// and how many items it has.
type TitleCount struct {
	Key     string
	Title   string
	Count   int
	Episode string // the episode of the series' newest item
}

// SeriesBest is the best resolution and HDR type ever listed for a series.
// Episode is the episode that first reached it, and OtherResolution and
// OtherHDR are the best of every other episode ("" when none).
type SeriesBest struct {
	Title           string
	Resolution      string
	HDR             string
	Seen            int64
	Episode         string
	OtherResolution string
	OtherHDR        string
}

const feedCols = `id, name, url, label, every, enabled, checked, ok, error, created`

func scanFeed(r rowScanner) (Feed, error) {
	var f Feed
	var enabled int
	err := r.Scan(&f.ID, &f.Name, &f.URL, &f.Label, &f.Every, &enabled, &f.Checked, &f.OK, &f.Error, &f.Created)
	f.Enabled = enabled != 0
	return f, err
}

// ListFeeds returns every feed by id. Never nil.
func (d *DB) ListFeeds() ([]Feed, error) {
	rows, err := d.sql.Query(`SELECT ` + feedCols + ` FROM feed ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Feed{}
	for rows.Next() {
		f, err := scanFeed(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFeed returns one feed; ok is false when the id is unknown.
func (d *DB) GetFeed(id int64) (Feed, bool, error) {
	f, err := scanFeed(d.sql.QueryRow(`SELECT `+feedCols+` FROM feed WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Feed{}, false, nil
	}
	return f, err == nil, err
}

// CreateFeed inserts f and returns its id. A zero Created means now, a zero
// Every means 300 seconds.
func (d *DB) CreateFeed(f Feed) (int64, error) {
	if f.Created == 0 {
		f.Created = time.Now().Unix()
	}
	if f.Every == 0 {
		f.Every = 300
	}
	res, err := d.sql.Exec(
		`INSERT INTO feed (name, url, label, every, enabled, checked, ok, error, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.Name, f.URL, f.Label, f.Every, boolInt(f.Enabled), f.Checked, f.OK, f.Error, f.Created)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateFeed writes name, url, label, every and enabled. It reports false when
// no row has that id. The check results are left alone.
func (d *DB) UpdateFeed(f Feed) (bool, error) {
	res, err := d.sql.Exec(`UPDATE feed SET name = ?, url = ?, label = ?, every = ?, enabled = ? WHERE id = ?`,
		f.Name, f.URL, f.Label, f.Every, boolInt(f.Enabled), f.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteFeed removes a feed and, by cascade, its items. A missing id is not an
// error.
func (d *DB) DeleteFeed(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM feed WHERE id = ?`, id)
	return err
}

// RemoveFeed deletes a feed and rewrites every show in the same transaction:
// respec gets each show and returns it changed, with changed false to leave
// it as it is.
func (d *DB) RemoveFeed(id int64, respec func(ShowRow) (ShowRow, bool)) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM feed WHERE id = ?`, id); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT ` + showCols + ` FROM show ORDER BY id`)
	if err != nil {
		return err
	}
	var shows []ShowRow
	for rows.Next() {
		s, err := scanShow(rows)
		if err != nil {
			rows.Close()
			return err
		}
		shows = append(shows, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, s := range shows {
		next, changed := respec(s)
		if !changed {
			continue
		}
		if _, err := tx.Exec(`UPDATE show SET spec = ?, enabled = ?, problem = ? WHERE id = ?`,
			next.Spec, boolInt(next.Enabled), next.Problem, s.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// NoteFeedChecked records a check at `at`. With errText empty the check worked
// (ok = at and the error clears); otherwise the error is stored and ok keeps
// its last value.
func (d *DB) NoteFeedChecked(id, at int64, errText string) error {
	if errText == "" {
		_, err := d.sql.Exec(`UPDATE feed SET checked = ?, ok = ?, error = '' WHERE id = ?`, at, at, id)
		return err
	}
	_, err := d.sql.Exec(`UPDATE feed SET checked = ?, error = ? WHERE id = ?`, at, errText, id)
	return err
}

// AddFeedItems stores items not already stored (same feed and guid) in one
// transaction and returns how many were new.
func (d *DB) AddFeedItems(items []FeedItem) (added int, err error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, it := range items {
		res, err := tx.Exec(`INSERT OR IGNORE INTO feed_item (feed_id, guid, title, link, published, seen, key, episode)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			it.FeedID, it.GUID, it.Title, it.Link, it.Published, it.Seen, it.Key, it.Episode)
		if err != nil {
			return 0, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return 0, err
		} else if n > 0 {
			added++
		}
	}
	return added, tx.Commit()
}

// feedFilter is " AND feed_id IN (?, …)" for the given feeds; nil means every feed.
func feedFilter(feedIDs []int64) (string, []any) {
	if len(feedIDs) == 0 {
		return "", nil
	}
	args := make([]any, len(feedIDs))
	for i, id := range feedIDs {
		args[i] = id
	}
	return " AND feed_id IN (?" + strings.Repeat(", ?", len(feedIDs)-1) + ")", args
}

// FeedItems returns the items of the given feeds (nil means every feed) first
// seen at or after `since`, oldest first. Never nil.
func (d *DB) FeedItems(feedIDs []int64, since int64) ([]FeedItem, error) {
	filter, args := feedFilter(feedIDs)
	rows, err := d.sql.Query(`SELECT id, feed_id, guid, title, link, published, seen, key, episode FROM feed_item
		WHERE seen >= ?`+filter+` ORDER BY seen, id`, append([]any{since}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FeedItem{}
	for rows.Next() {
		var it FeedItem
		if err := rows.Scan(&it.ID, &it.FeedID, &it.GUID, &it.Title, &it.Link, &it.Published, &it.Seen, &it.Key, &it.Episode); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// BrowseFeedItems returns up to limit items of one feed, newest first, whose
// title holds every word of q (case ignored; "" means every item), and how
// many items match in all. Never nil.
func (d *DB) BrowseFeedItems(feedID int64, q string, limit int) ([]FeedItem, int, error) {
	where, args := `feed_id = ?`, []any{feedID}
	for _, w := range strings.Fields(q) {
		w = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w)
		where += ` AND title LIKE ? ESCAPE '\'`
		args = append(args, "%"+w+"%")
	}
	var total int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM feed_item WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := d.sql.Query(`SELECT id, feed_id, guid, title, link, published, seen, key, episode FROM feed_item
		WHERE `+where+` ORDER BY seen DESC, id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []FeedItem{}
	for rows.Next() {
		var it FeedItem
		if err := rows.Scan(&it.ID, &it.FeedID, &it.GUID, &it.Title, &it.Link, &it.Published, &it.Seen, &it.Key, &it.Episode); err != nil {
			return nil, 0, err
		}
		out = append(out, it)
	}
	return out, total, rows.Err()
}

// GetFeedItem returns one stored item.
func (d *DB) GetFeedItem(id int64) (FeedItem, bool, error) {
	var it FeedItem
	err := d.sql.QueryRow(`SELECT id, feed_id, guid, title, link, published, seen, key, episode FROM feed_item WHERE id = ?`, id).
		Scan(&it.ID, &it.FeedID, &it.GUID, &it.Title, &it.Link, &it.Published, &it.Seen, &it.Key, &it.Episode)
	if errors.Is(err, sql.ErrNoRows) {
		return FeedItem{}, false, nil
	}
	return it, err == nil, err
}

// KeyFeed is one series key and a feed it appears on.
type KeyFeed struct {
	Key    string
	FeedID int64
}

// SeriesKeys returns every distinct (series key, feed) pair in the stored
// items, so a caller can pick the series a show follows without loading any
// item. One index scan, however many items there are. Never nil.
func (d *DB) SeriesKeys() ([]KeyFeed, error) {
	rows, err := d.sql.Query(`SELECT DISTINCT key, feed_id FROM feed_item WHERE key != '' ORDER BY key, feed_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KeyFeed{}
	for rows.Next() {
		var kf KeyFeed
		if err := rows.Scan(&kf.Key, &kf.FeedID); err != nil {
			return nil, err
		}
		out = append(out, kf)
	}
	return out, rows.Err()
}

// FeedItemsByKeys returns the items of the given series keys on the given
// feeds (nil means every feed) first seen at or after `since`, oldest first.
// Keys are looked up in chunks of 500. Never nil.
func (d *DB) FeedItemsByKeys(keys []string, feedIDs []int64, since int64) ([]FeedItem, error) {
	filter, fargs := feedFilter(feedIDs)
	out := []FeedItem{}
	for start := 0; start < len(keys); start += 500 {
		chunk := keys[start:min(start+500, len(keys))]
		args := []any{since}
		for _, k := range chunk {
			args = append(args, k)
		}
		args = append(args, fargs...)
		rows, err := d.sql.Query(`SELECT id, feed_id, guid, title, link, published, seen, key, episode FROM feed_item
			WHERE seen >= ? AND key IN (?`+strings.Repeat(", ?", len(chunk)-1)+`)`+filter, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var it FeedItem
			if err := rows.Scan(&it.ID, &it.FeedID, &it.GUID, &it.Title, &it.Link, &it.Published, &it.Seen, &it.Key, &it.Episode); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, it)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seen != out[j].Seen {
			return out[i].Seen < out[j].Seen
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// OldestSeen returns the first-seen time of the oldest item on the given
// feeds (nil means every feed), or 0 when there is none.
func (d *DB) OldestSeen(feedIDs []int64) (int64, error) {
	filter, args := feedFilter(feedIDs)
	var oldest sql.NullInt64
	err := d.sql.QueryRow(`SELECT MIN(seen) FROM feed_item WHERE 1 = 1`+filter, args...).Scan(&oldest)
	return oldest.Int64, err
}

// FeedTitles returns each distinct series key in the given feeds (nil means
// every feed) with a display title and its item count, most items first, then
// by key. The title is read from the series' newest item. Never nil.
func (d *DB) FeedTitles(feedIDs []int64) ([]TitleCount, error) {
	filter, args := feedFilter(feedIDs)
	// With a lone MAX(), SQLite takes the bare column from the row holding it.
	// seen and id together pick one newest row even when several share a seen.
	rows, err := d.sql.Query(`SELECT key, title, episode, COUNT(*), MAX(seen * 4294967296 + id) FROM feed_item
		WHERE key != ''`+filter+` GROUP BY key ORDER BY COUNT(*) DESC, key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TitleCount{}
	for rows.Next() {
		var tc TitleCount
		var raw string
		var newest int64
		if err := rows.Scan(&tc.Key, &raw, &tc.Episode, &tc.Count, &newest); err != nil {
			return nil, err
		}
		tc.Title = release.Parse(raw).Title
		if tc.Title == "" {
			tc.Title = tc.Key
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}

// NewestTitle is the newest feed title filed under series key, and whether
// there is one.
func (d *DB) NewestTitle(key string) (string, bool, error) {
	var t string
	err := d.sql.QueryRow(`SELECT title FROM feed_item WHERE key = ? ORDER BY seen DESC, id DESC LIMIT 1`, key).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return t, err == nil, err
}

var (
	resOrder = map[string]int{"2160p": 4, "1080p": 3, "720p": 2, "480p": 1}
	hdrOrder = map[string]int{"DV.HDR": 3, "HDR": 2, "DV": 1}
)

// NoteSeriesBest remembers the best copy listed for a series, by the episode
// it is a copy of. A copy that outranks the stored one (resolution first, then
// HDR: DV.HDR > HDR > DV > SDR) replaces it; an equal one refreshes `seen`; a
// lesser one changes only the best of the other episodes, unless the stored
// one has not been seen for longer than the memory window. Beside the best it
// keeps the episode that reached it and the best of every other episode, so
// the usual form of a series is never learned from the episode being decided.
func (d *DB) NoteSeriesBest(key, episode, title, resolution, hdr string, at int64) error {
	var cur SeriesBest
	err := d.sql.QueryRow(`SELECT title, resolution, hdr, seen, episode, other_resolution, other_hdr FROM series_best WHERE key = ?`, key).
		Scan(&cur.Title, &cur.Resolution, &cur.HDR, &cur.Seen, &cur.Episode, &cur.OtherResolution, &cur.OtherHDR)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = d.sql.Exec(`INSERT INTO series_best (key, title, resolution, hdr, seen, episode) VALUES (?, ?, ?, ?, ?, ?)`,
			key, title, resolution, hdr, at, episode)
		return err
	}
	if err != nil {
		return err
	}
	rank := func(res, h string) int { return resOrder[res]*10 + hdrOrder[h] }
	now, top := rank(resolution, hdr), rank(cur.Resolution, cur.HDR)
	same := episode == cur.Episode
	next := cur
	switch {
	case cur.Seen < at-bestWindow: // forgotten: start again from this copy
		next = SeriesBest{Title: title, Resolution: resolution, HDR: hdr, Seen: at, Episode: episode}
	case now > top:
		if !same { // the old best was another episode's
			next.OtherResolution, next.OtherHDR = cur.Resolution, cur.HDR
		}
		next.Title, next.Resolution, next.HDR, next.Seen, next.Episode = title, resolution, hdr, at, episode
	case now == top:
		if at > next.Seen {
			next.Seen = at
		}
		if !same { // another episode reached it too
			next.OtherResolution, next.OtherHDR = resolution, hdr
		}
	case !same && now > rank(cur.OtherResolution, cur.OtherHDR):
		next.OtherResolution, next.OtherHDR = resolution, hdr
	}
	if next == cur {
		return nil
	}
	_, err = d.sql.Exec(`UPDATE series_best SET title = ?, resolution = ?, hdr = ?, seen = ?, episode = ?,
		other_resolution = ?, other_hdr = ? WHERE key = ?`,
		next.Title, next.Resolution, next.HDR, next.Seen, next.Episode, next.OtherResolution, next.OtherHDR, key)
	return err
}

// SeriesBest returns what is remembered for each series seen at or after
// `since`, keyed by series key. Never nil.
func (d *DB) SeriesBest(since int64) (map[string]SeriesBest, error) {
	rows, err := d.sql.Query(`SELECT key, title, resolution, hdr, seen, episode, other_resolution, other_hdr
		FROM series_best WHERE seen >= ?`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]SeriesBest{}
	for rows.Next() {
		var k string
		var b SeriesBest
		if err := rows.Scan(&k, &b.Title, &b.Resolution, &b.HDR, &b.Seen, &b.Episode, &b.OtherResolution, &b.OtherHDR); err != nil {
			return nil, err
		}
		out[k] = b
	}
	return out, rows.Err()
}

// PruneFeedItems deletes items first seen before the cut and returns how many.
func (d *DB) PruneFeedItems(before int64) (int, error) {
	res, err := d.sql.Exec(`DELETE FROM feed_item WHERE seen < ?`, before)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

const showCols = `id, name, spec, enabled, created, source, problem`

func scanShow(r rowScanner) (ShowRow, error) {
	var s ShowRow
	var enabled int
	err := r.Scan(&s.ID, &s.Name, &s.Spec, &enabled, &s.Created, &s.Source, &s.Problem)
	s.Enabled = enabled != 0
	return s, err
}

// ListShows returns every followed show by id. Never nil.
func (d *DB) ListShows() ([]ShowRow, error) {
	rows, err := d.sql.Query(`SELECT ` + showCols + ` FROM show ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShowRow{}
	for rows.Next() {
		s, err := scanShow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetShow returns one show; ok is false when the id is unknown.
func (d *DB) GetShow(id int64) (ShowRow, bool, error) {
	s, err := scanShow(d.sql.QueryRow(`SELECT `+showCols+` FROM show WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ShowRow{}, false, nil
	}
	return s, err == nil, err
}

// CreateShow inserts s and returns its id. A zero Created means now.
func (d *DB) CreateShow(s ShowRow) (int64, error) {
	if s.Created == 0 {
		s.Created = time.Now().Unix()
	}
	res, err := d.sql.Exec(`INSERT INTO show (name, spec, enabled, created, source, problem) VALUES (?, ?, ?, ?, ?, ?)`,
		s.Name, s.Spec, boolInt(s.Enabled), s.Created, s.Source, s.Problem)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateShow writes name, spec, enabled and problem. It reports false when no
// row has that id.
func (d *DB) UpdateShow(s ShowRow) (bool, error) {
	res, err := d.sql.Exec(`UPDATE show SET name = ?, spec = ?, enabled = ?, problem = ? WHERE id = ?`,
		s.Name, s.Spec, boolInt(s.Enabled), s.Problem, s.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteShow removes a show. Its grabs stay as history. A missing id is not an
// error.
func (d *DB) DeleteShow(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM show WHERE id = ?`, id)
	return err
}

// SetShowEnabled turns a show on or off.
func (d *DB) SetShowEnabled(id int64, on bool) error {
	_, err := d.sql.Exec(`UPDATE show SET enabled = ? WHERE id = ?`, boolInt(on), id)
	return err
}

// TurnShow turns a show on or off in one transaction, writing the spec respec
// returns for it (given the stored spec and whether the show was on). A show
// Agos paused (it has a problem) stays off. A missing id is not an error.
func (d *DB) TurnShow(id int64, on bool, respec func(spec string, wasOn bool) string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var spec, problem string
	var enabled int
	err = tx.QueryRow(`SELECT spec, enabled, problem FROM show WHERE id = ?`, id).Scan(&spec, &enabled, &problem)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if on && problem != "" { // paused by Agos: only an edit of the show turns it on
		return nil
	}
	if _, err := tx.Exec(`UPDATE show SET enabled = ?, spec = ? WHERE id = ?`, boolInt(on), respec(spec, enabled != 0), id); err != nil {
		return err
	}
	return tx.Commit()
}

const grabCols = `id, show_id, episode, item_id, link, hash, title, at, state, tries, reason, source`

func scanGrab(r rowScanner) (Grab, error) {
	var g Grab
	err := r.Scan(&g.ID, &g.ShowID, &g.Episode, &g.ItemID, &g.Link, &g.Hash, &g.Title, &g.At, &g.State, &g.Tries, &g.Reason, &g.Source)
	return g, err
}

func (d *DB) grabQuery(q string, args ...any) ([]Grab, error) {
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grab{}
	for rows.Next() {
		g, err := scanGrab(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Grabs returns the grabs of one show, oldest first. Never nil.
func (d *DB) Grabs(showID int64) ([]Grab, error) {
	return d.grabQuery(`SELECT `+grabCols+` FROM grab WHERE show_id = ? ORDER BY at, id`, showID)
}

// FailedGrabs returns the grabs that gave up, oldest first. Never nil.
func (d *DB) FailedGrabs() ([]Grab, error) {
	return d.grabQuery(`SELECT ` + grabCols + ` FROM grab WHERE state = 'failed' ORDER BY at, id`)
}

// Outside reports whether no follow made the grab: ruTorrent's history, or a
// torrent picked from a feed by hand. Every follow that matches its episode
// counts it as held.
func (g Grab) Outside() bool { return g.Source == "rutorrent" || g.Source == "manual" }

// AllGrabs returns every grab, oldest first. Never nil.
func (d *DB) AllGrabs() ([]Grab, error) {
	return d.grabQuery(`SELECT ` + grabCols + ` FROM grab ORDER BY at, id`)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertGrab(q execer, g Grab) (int64, error) {
	if g.At == 0 {
		g.At = time.Now().Unix()
	}
	if g.State == "" {
		g.State = "grabbed"
	}
	if g.Source == "" {
		g.Source = "agos"
	}
	res, err := q.Exec(`INSERT INTO grab (show_id, episode, item_id, link, hash, title, at, state, tries, reason, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.ShowID, g.Episode, g.ItemID, g.Link, g.Hash, g.Title, g.At, g.State, g.Tries, g.Reason, g.Source)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// AddGrab inserts g and returns its id. A zero At means now, an empty State
// "grabbed" and an empty Source "agos".
func (d *DB) AddGrab(g Grab) (int64, error) { return insertGrab(d.sql, g) }

// UpdateGrab writes every field of g but its id.
func (d *DB) UpdateGrab(g Grab) error {
	_, err := d.sql.Exec(`UPDATE grab SET show_id = ?, episode = ?, item_id = ?, link = ?, hash = ?, title = ?,
		at = ?, state = ?, tries = ?, reason = ?, source = ? WHERE id = ?`,
		g.ShowID, g.Episode, g.ItemID, g.Link, g.Hash, g.Title, g.At, g.State, g.Tries, g.Reason, g.Source, g.ID)
	return err
}

// GetGrab returns one grab.
func (d *DB) GetGrab(id int64) (Grab, bool, error) {
	g, err := scanGrab(d.sql.QueryRow(`SELECT `+grabCols+` FROM grab WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Grab{}, false, nil
	}
	return g, err == nil, err
}

// DismissGrab marks a failed grab as let go. The row stays, so the engine
// knows never to try that copy again. Any other row is left as it is.
func (d *DB) DismissGrab(id int64) error {
	_, err := d.sql.Exec(`UPDATE grab SET state = 'dismissed' WHERE id = ? AND state = 'failed'`, id)
	return err
}

// DeleteGrab removes a grab row. A missing id is not an error.
func (d *DB) DeleteGrab(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM grab WHERE id = ?`, id)
	return err
}

// AddImportedGrabs stores history from another program in one transaction,
// with Source "rutorrent" unless set. A grab whose link is already in a
// grabbed row (including earlier in the same batch) is skipped; one with no
// link is skipped when its hash is. It returns how many were added.
func (d *DB) AddImportedGrabs(gs []Grab) (int, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added, err := addImportedGrabs(tx, gs)
	if err != nil {
		return 0, err
	}
	return added, tx.Commit()
}

type queryExecer interface {
	execer
	QueryRow(query string, args ...any) *sql.Row
}

func addImportedGrabs(tx queryExecer, gs []Grab) (int, error) {
	added := 0
	for _, g := range gs {
		var n int
		var err error
		switch {
		case g.Link != "":
			err = tx.QueryRow(`SELECT COUNT(*) FROM grab WHERE state = 'grabbed' AND link = ?`, g.Link).Scan(&n)
		case g.Hash != "":
			err = tx.QueryRow(`SELECT COUNT(*) FROM grab WHERE state = 'grabbed' AND hash = ? COLLATE NOCASE`, g.Hash).Scan(&n)
		}
		if err != nil {
			return 0, err
		}
		if n > 0 {
			continue
		}
		if g.Source == "" {
			g.Source = "rutorrent"
		}
		if _, err := insertGrab(tx, g); err != nil {
			return 0, err
		}
		added++
	}
	return added, nil
}

// Import is what the ruTorrent import stores, all in one transaction.
type Import struct {
	// Feeds are stored unless a feed with the same URL exists.
	Feeds []Feed
	// Shows is called once the feeds are stored, with the id of each feed in
	// Feeds (the existing one's id when it was already there). The shows it
	// returns are stored unless a show with the same name (any case) exists.
	Shows func(feedIDs []int64) []ShowRow
	// Grabs are stored as AddImportedGrabs does.
	Grabs []Grab
	// Activity, when set, is called with what was added and its result stored
	// if anything was.
	Activity func(feeds, shows, grabs int) Activity
	// Respecs rewrite existing shows' specs: each applies only while the show
	// is still paused and its spec is still From.
	Respecs []Respec
}

// Respec is one stored show's spec to replace, From being what it must still
// be.
type Respec struct {
	ID       int64
	From, To string
}

// ImportFollow stores an Import and returns how many feeds, shows and grabs
// were new and how many shows were respecced. Either all of it is stored or
// none.
func (d *DB) ImportFollow(imp Import) (feeds, shows, grabs, updated int, err error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer tx.Rollback()
	ids := make([]int64, len(imp.Feeds))
	for i, f := range imp.Feeds {
		err := tx.QueryRow(`SELECT id FROM feed WHERE url = ?`, f.URL).Scan(&ids[i])
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, 0, 0, 0, err
		}
		if f.Created == 0 {
			f.Created = time.Now().Unix()
		}
		if f.Every == 0 {
			f.Every = 300
		}
		res, err := tx.Exec(
			`INSERT INTO feed (name, url, label, every, enabled, checked, ok, error, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			f.Name, f.URL, f.Label, f.Every, boolInt(f.Enabled), f.Checked, f.OK, f.Error, f.Created)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		if ids[i], err = res.LastInsertId(); err != nil {
			return 0, 0, 0, 0, err
		}
		feeds++
	}
	if imp.Shows != nil {
		for _, s := range imp.Shows(ids) {
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM show WHERE name = ? COLLATE NOCASE`, s.Name).Scan(&n); err != nil {
				return 0, 0, 0, 0, err
			}
			if n > 0 {
				continue
			}
			if s.Created == 0 {
				s.Created = time.Now().Unix()
			}
			if _, err := tx.Exec(`INSERT INTO show (name, spec, enabled, created, source, problem) VALUES (?, ?, ?, ?, ?, ?)`,
				s.Name, s.Spec, boolInt(s.Enabled), s.Created, s.Source, s.Problem); err != nil {
				return 0, 0, 0, 0, err
			}
			shows++
		}
	}
	if grabs, err = addImportedGrabs(tx, imp.Grabs); err != nil {
		return 0, 0, 0, 0, err
	}
	for _, rs := range imp.Respecs {
		res, err := tx.Exec(`UPDATE show SET spec = ? WHERE id = ? AND spec = ? AND enabled = 0`, rs.To, rs.ID, rs.From)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, 0, 0, 0, err
		}
		updated += int(n)
	}
	if imp.Activity != nil && feeds+shows+grabs > 0 {
		a := imp.Activity(feeds, shows, grabs)
		if a.At == 0 {
			a.At = time.Now().Unix()
		}
		if _, err := tx.Exec(`INSERT INTO activity (at, kind, hash, name, detail) VALUES (?, ?, ?, ?, ?)`,
			a.At, a.Kind, a.Hash, a.Name, a.Detail); err != nil {
			return 0, 0, 0, 0, err
		}
	}
	return feeds, shows, grabs, updated, tx.Commit()
}

// known returns which of values appear in grab.<col> of a row in state
// "grabbed": a "retry" or "failed" row never loaded anything, so it proves
// nothing. The comparison ignores case; the result is keyed by the values as
// given.
func (d *DB) known(col string, values []string) (map[string]bool, error) {
	out := map[string]bool{}
	for start := 0; start < len(values); start += 500 {
		end := min(start+500, len(values))
		chunk := values[start:end]
		args := make([]any, len(chunk))
		for i, v := range chunk {
			args[i] = v
		}
		rows, err := d.sql.Query(`SELECT DISTINCT `+col+` FROM grab WHERE state = 'grabbed' AND `+col+` != '' AND `+col+
			` COLLATE NOCASE IN (?`+strings.Repeat(", ?", len(chunk)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		have := map[string]bool{}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return nil, err
			}
			have[strings.ToLower(v)] = true
		}
		rows.Close()
		for _, v := range chunk {
			if have[strings.ToLower(v)] {
				out[v] = true
			}
		}
	}
	return out, nil
}

// KnownLinks returns which of the links are already in a grabbed row, keyed by
// the link as given.
func (d *DB) KnownLinks(links []string) (map[string]bool, error) { return d.known("link", links) }

// KnownHashes returns which of the hashes are already in a grabbed row,
// ignoring case, keyed by the hash as given.
func (d *DB) KnownHashes(hashes []string) (map[string]bool, error) { return d.known("hash", hashes) }

// FeedItemCounts returns how many items each feed holds, keyed by feed id.
func (d *DB) FeedItemCounts() (map[int64]int, error) {
	rows, err := d.sql.Query(`SELECT feed_id, COUNT(*) FROM feed_item GROUP BY feed_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// BackfillUnits gives each stored item with no unit (stored before every
// release had one, when only episodes were keyed) its key and unit, read from
// its title as the poller reads a new one. Rows that still have none (a title
// that names nothing) are left as they are, so a second pass changes nothing.
// It returns how many rows it changed.
func (d *DB) BackfillUnits() (int, error) {
	rows, err := d.sql.Query(`SELECT id, title, key FROM feed_item WHERE episode = ''`)
	if err != nil {
		return 0, err
	}
	type fix struct {
		id        int64
		key, unit string
	}
	var fixes []fix
	for rows.Next() {
		var id int64
		var title, key string
		if err := rows.Scan(&id, &title, &key); err != nil {
			rows.Close()
			return 0, err
		}
		r := release.Parse(title)
		if u := r.Unit(); u != "" {
			fixes = append(fixes, fix{id, r.Key, u})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(fixes) == 0 {
		return 0, err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	st, err := tx.Prepare(`UPDATE feed_item SET key = ?, episode = ? WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	for _, f := range fixes {
		if _, err := st.Exec(f.key, f.unit, f.id); err != nil {
			return 0, err
		}
	}
	return len(fixes), tx.Commit()
}
