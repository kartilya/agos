package db

import (
	"database/sql"
)

// RulePick is one torrent in a rule's shadow record. Picked is 0 for a miss: a
// torrent of the rule's kind that was removed without the rule picking it.
type RulePick struct {
	RuleID int64  `json:"-"`
	Hash   string `json:"hash"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Picked int64  `json:"picked"`
	Gone   int64  `json:"gone"`
}

// shadowQ is what *sql.DB and *sql.Tx share.
type shadowQ interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
}

// ShadowTx writes the shadow record inside one transaction.
type ShadowTx struct{ q shadowQ }

// NotePicked records that the rule picked the torrent at `at`. An existing row
// is left alone.
func (t ShadowTx) NotePicked(ruleID int64, hash, name string, size, at int64) error {
	_, err := t.q.Exec(`INSERT OR IGNORE INTO rule_pick (rule_id, hash, name, size, picked) VALUES (?, ?, ?, ?, ?)`,
		ruleID, hash, name, size, at)
	return err
}

// NoteGone records that the torrent left rtorrent's list at `at`: it sets gone
// on a picked row, and otherwise records a miss (picked 0).
func (t ShadowTx) NoteGone(ruleID int64, hash, name string, size, at int64) error {
	res, err := t.q.Exec(`UPDATE rule_pick SET gone = ? WHERE rule_id = ? AND hash = ? AND picked > 0`, at, ruleID, hash)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	_, err = t.q.Exec(`INSERT OR IGNORE INTO rule_pick (rule_id, hash, name, size, picked, gone) VALUES (?, ?, ?, ?, 0, ?)`,
		ruleID, hash, name, size, at)
	return err
}

// NoteBack undoes NoteGone for a torrent that reappeared: gone goes back to 0
// and a miss row is deleted.
func (t ShadowTx) NoteBack(ruleID int64, hash string) error {
	if _, err := t.q.Exec(`DELETE FROM rule_pick WHERE rule_id = ? AND hash = ? AND picked = 0`, ruleID, hash); err != nil {
		return err
	}
	_, err := t.q.Exec(`UPDATE rule_pick SET gone = 0 WHERE rule_id = ? AND hash = ?`, ruleID, hash)
	return err
}

// RulePicks returns everything recorded for the rule. Never nil.
func (t ShadowTx) RulePicks(ruleID int64) ([]RulePick, error) {
	return t.pickQuery(`SELECT rule_id, hash, name, size, picked, gone FROM rule_pick WHERE rule_id = ? ORDER BY picked, hash`, ruleID)
}

func (t ShadowTx) pickQuery(q string, args ...any) ([]RulePick, error) {
	rows, err := t.q.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RulePick{}
	for rows.Next() {
		var p RulePick
		if err := rows.Scan(&p.RuleID, &p.Hash, &p.Name, &p.Size, &p.Picked, &p.Gone); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GoneRows returns the rule's rows whose torrent has left (gone != 0).
func (t ShadowTx) GoneRows(ruleID int64) ([]RulePick, error) {
	return t.pickQuery(`SELECT rule_id, hash, name, size, picked, gone FROM rule_pick WHERE rule_id = ? AND gone != 0`, ruleID)
}

// RowsFor returns the rule's rows for these hashes, those that exist.
func (t ShadowTx) RowsFor(ruleID int64, hashes []string) ([]RulePick, error) {
	out := []RulePick{}
	for _, h := range hashes {
		rows, err := t.pickQuery(`SELECT rule_id, hash, name, size, picked, gone FROM rule_pick WHERE rule_id = ? AND hash = ?`, ruleID, h)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// DeleteRulePicks forgets a rule's record.
func (t ShadowTx) DeleteRulePicks(ruleID int64) error {
	_, err := t.q.Exec(`DELETE FROM rule_pick WHERE rule_id = ?`, ruleID)
	return err
}

func (d *DB) shadow() ShadowTx { return ShadowTx{d.sql} }

func (d *DB) NotePicked(ruleID int64, hash, name string, size, at int64) error {
	return d.shadow().NotePicked(ruleID, hash, name, size, at)
}
func (d *DB) NoteGone(ruleID int64, hash, name string, size, at int64) error {
	return d.shadow().NoteGone(ruleID, hash, name, size, at)
}
func (d *DB) NoteBack(ruleID int64, hash string) error   { return d.shadow().NoteBack(ruleID, hash) }
func (d *DB) RulePicks(ruleID int64) ([]RulePick, error) { return d.shadow().RulePicks(ruleID) }
func (d *DB) DeleteRulePicks(ruleID int64) error         { return d.shadow().DeleteRulePicks(ruleID) }

// InTx runs fn in one transaction (the connection is the only one, so it also
// keeps other writers out), committed if fn returns nil.
func (d *DB) InTx(fn func(ShadowTx) error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	if err := fn(ShadowTx{tx}); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// RestartSaved moves a saved item's created time, which starts its shadow week
// again.
func (t ShadowTx) RestartSaved(id int64, at int64) error {
	_, err := t.q.Exec(`UPDATE saved SET created = ? WHERE id = ?`, at, id)
	return err
}

// ListSaved is DB.ListSaved inside the transaction.
func (t ShadowTx) ListSaved() ([]Saved, error) {
	rows, err := t.q.Query(`SELECT ` + savedCols + ` FROM saved ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Saved{}
	for rows.Next() {
		s, err := scanSaved(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetSaved is DB.GetSaved inside the transaction.
func (t ShadowTx) GetSaved(id int64) (Saved, bool, error) {
	rows, err := t.q.Query(`SELECT `+savedCols+` FROM saved WHERE id = ?`, id)
	if err != nil {
		return Saved{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Saved{}, false, rows.Err()
	}
	s, err := scanSaved(rows)
	return s, err == nil, err
}

// UpdateSaved is DB.UpdateSaved inside the transaction.
func (t ShadowTx) UpdateSaved(s Saved) (bool, error) {
	res, err := t.q.Exec(
		`UPDATE saved SET name = ?, sentence = ?, action = ?, enabled = ?, snoozed = ? WHERE id = ?`,
		s.Name, s.Sentence, s.Action, boolInt(s.Enabled), s.Snoozed, s.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteSaved is DB.DeleteSaved inside the transaction.
func (t ShadowTx) DeleteSaved(id int64) error {
	_, err := t.q.Exec(`DELETE FROM saved WHERE id = ?`, id)
	return err
}

// RestartSaved moves a saved item's created time, which starts its shadow week
// again.
func (d *DB) RestartSaved(id int64, at int64) error { return d.shadow().RestartSaved(id, at) }
