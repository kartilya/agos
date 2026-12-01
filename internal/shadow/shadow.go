// Package shadow records what each rule would have done, so its first week
// can be judged before anyone lets it act. It reads the torrent list and
// writes only its own table; it never changes a torrent.
package shadow

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/rules"
)

const (
	week = 7 * 24 * 3600
	// recordFor is how long a rule is recorded: its week, plus two days so a
	// late pick can still be seen leaving or counted as still here.
	recordFor   = 9 * 24 * 3600
	stillHereAt = 48 * 3600
	// MaxListed bounds each list the interface is given.
	MaxListed = 500
	// bigDrop: a list with fewer than half the torrents of the last one, that
	// is missing more than this many, is taken as rtorrent still loading.
	bigDrop = 20
)

// Tracker compares each torrent list with the last one it saw.
type Tracker struct {
	db    *db.DB
	clock func() time.Time

	mu   sync.Mutex
	last map[string]client.Torrent // nil until the first list
}

func New(d *db.DB, clock func() time.Time) *Tracker { return &Tracker{db: d, clock: clock} }

// Observe compares this list with the last one it saw. For each rule (enabled
// or not, action not empty) in its first nine days: every torrent the rule
// picks now is noted as picked; every torrent that was in the last list and is
// not in this one is noted as gone if the rule had picked it, or as a miss if
// it was of the rule's kind (rules.SameKind against its last seen state), left
// after the rule was made, and is not held. The saved rules are read inside the
// transaction, so an edit or delete can't be written over. An empty list, or a
// sudden large drop, is rtorrent not ready and is ignored; so is a failure to
// read the rules, and the last list stays the baseline. It never changes a
// torrent.
func (t *Tracker) Observe(torrents []client.Torrent, hold string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(torrents) == 0 {
		return
	}
	cur := make(map[string]client.Torrent, len(torrents))
	for _, x := range torrents {
		cur[x.Hash] = x
	}
	var left []client.Torrent // in the last list, not in this one
	for h, x := range t.last {
		if _, ok := cur[h]; !ok {
			left = append(left, x)
		}
	}
	if len(left) > bigDrop && len(cur)*2 < len(t.last) {
		return // keep the last list as the baseline
	}
	now := t.clock().Unix()
	err := t.db.InTx(func(tx db.ShadowTx) error {
		saved, err := tx.ListSaved()
		if err != nil {
			return err
		}
		for _, row := range saved {
			if row.Action == rules.ActionNone || now >= row.Created+recordFor {
				continue
			}
			var sen rules.Sentence
			if json.Unmarshal([]byte(row.Sentence), &sen) != nil {
				continue
			}
			if err := t.observeRule(tx, row, sen, torrents, cur, left, now, hold); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Error("shadow: recording failed", "err", err)
		return
	}
	t.last = cur
}

func (t *Tracker) observeRule(tx db.ShadowTx, row db.Saved, sen rules.Sentence, torrents []client.Torrent,
	cur map[string]client.Torrent, left []client.Torrent, now int64, hold string) error {
	// A torrent that was gone and is back.
	gone, err := tx.GoneRows(row.ID)
	if err != nil {
		return err
	}
	for _, p := range gone {
		if _, here := cur[p.Hash]; here {
			if err := tx.NoteBack(row.ID, p.Hash); err != nil {
				return err
			}
		}
	}
	hashes := make([]string, len(left))
	for i, x := range left {
		hashes[i] = x.Hash
	}
	rows, err := tx.RowsFor(row.ID, hashes)
	if err != nil {
		return err
	}
	known := make(map[string]db.RulePick, len(rows))
	for _, p := range rows {
		known[p.Hash] = p
	}
	for _, x := range left {
		p, ok := known[x.Hash]
		switch {
		case ok && p.Picked > 0:
			if p.Gone == 0 {
				if err := tx.NoteGone(row.ID, x.Hash, x.Name, x.Size, now); err != nil {
					return err
				}
			}
		case ok: // already a miss
		case now >= row.Created && rules.SameKind(sen, x) && !held(hold, x):
			if err := tx.NoteGone(row.ID, x.Hash, x.Name, x.Size, now); err != nil {
				return err
			}
		}
	}
	for _, h := range rules.Evaluate(sen, torrents, now, hold).Hashes {
		x := cur[h]
		if err := tx.NotePicked(row.ID, h, x.Name, x.Size, now); err != nil {
			return err
		}
	}
	return nil
}

func held(hold string, x client.Torrent) bool { return hold != "" && strings.EqualFold(x.Label, hold) }

// Poll asks Run for one more look. The channel holds one: while a look is being
// recorded, one more poll waits in it and any others are dropped. Run takes the
// torrent list when it handles the poll, not when the poll arrived. Poll never
// blocks.
func Poll(trigger chan<- struct{}) {
	select {
	case trigger <- struct{}{}:
	default:
	}
}

// Run feeds the tracker from trigger until ctx ends. snapshot returns the
// current list and the hold label.
func (t *Tracker) Run(ctx context.Context, trigger <-chan struct{}, snapshot func() ([]client.Torrent, string)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-trigger:
			ts, hold := snapshot()
			t.Observe(ts, hold)
		}
	}
}

// Report is the shadow week in numbers.
type Report struct {
	Since     int64 `json:"since"` // the rule's created time
	Ready     bool  `json:"ready"` // seven days have passed since Since
	Picked    int   `json:"picked"`
	Removed   int   `json:"removed"`   // picked and gone
	StillHere int   `json:"stillHere"` // picked more than 48 h ago and not gone
	Missed    int   `json:"missed"`    // gone without having been picked
}

func stillHere(p db.RulePick, now int64) bool {
	return p.Picked > 0 && p.Gone == 0 && now-p.Picked > stillHereAt
}

func Summarise(picks []db.RulePick, since, now int64) Report {
	r := Report{Since: since, Ready: now >= since+week}
	for _, p := range picks {
		switch {
		case p.Picked == 0:
			r.Missed++
			continue
		case p.Gone != 0:
			r.Removed++
		case stillHere(p, now):
			r.StillHere++
		}
		r.Picked++
	}
	return r
}

// Lists returns the picked-and-still-here and the missed torrents, newest
// first, at most MaxListed each. Never nil.
func Lists(picks []db.RulePick, now int64) (here, missed []db.RulePick) {
	here, missed = []db.RulePick{}, []db.RulePick{}
	for _, p := range picks {
		switch {
		case p.Picked == 0:
			missed = append(missed, p)
		case stillHere(p, now):
			here = append(here, p)
		}
	}
	sort.Slice(here, func(i, j int) bool { return here[i].Picked > here[j].Picked })
	sort.Slice(missed, func(i, j int) bool { return missed[i].Gone > missed[j].Gone })
	if len(here) > MaxListed {
		here = here[:MaxListed]
	}
	if len(missed) > MaxListed {
		missed = missed[:MaxListed]
	}
	return here, missed
}
