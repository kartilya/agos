package db

import (
	"time"
)

// Saved is a saved filter (Action empty) or a rule (Action set). The sentence
// stays raw JSON here; the API layer decodes it.
type Saved struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Sentence string `json:"-"`
	Action   string `json:"action"`
	Enabled  bool   `json:"enabled"`
	Snoozed  string `json:"-"` // fingerprint the owner said "Not now" to
	Created  int64  `json:"created"`
}

const savedCols = `id, name, sentence, action, enabled, snoozed, created`

type rowScanner interface{ Scan(dest ...any) error }

func scanSaved(r rowScanner) (Saved, error) {
	var s Saved
	var enabled int
	err := r.Scan(&s.ID, &s.Name, &s.Sentence, &s.Action, &enabled, &s.Snoozed, &s.Created)
	s.Enabled = enabled != 0
	return s, err
}

// ListSaved returns every saved filter and rule by creation, then id. Never nil.
func (d *DB) ListSaved() ([]Saved, error) { return d.shadow().ListSaved() }

// GetSaved returns one saved item; ok is false when the id is unknown.
func (d *DB) GetSaved(id int64) (Saved, bool, error) { return d.shadow().GetSaved(id) }

// CreateSaved inserts s and returns its id. A zero Created means now.
func (d *DB) CreateSaved(s Saved) (int64, error) {
	if s.Created == 0 {
		s.Created = time.Now().Unix()
	}
	res, err := d.sql.Exec(
		`INSERT INTO saved (name, sentence, action, enabled, snoozed, created) VALUES (?, ?, ?, ?, ?, ?)`,
		s.Name, s.Sentence, s.Action, boolInt(s.Enabled), s.Snoozed, s.Created)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateSaved writes name, sentence, action, enabled and the "Not now"
// fingerprint (s.Snoozed; "" clears it). It reports false when no row has that
// id.
func (d *DB) UpdateSaved(s Saved) (bool, error) { return d.shadow().UpdateSaved(s) }

// DeleteSaved removes a saved item. A missing id is not an error.
func (d *DB) DeleteSaved(id int64) error { return d.shadow().DeleteSaved(id) }

// SnoozeSaved records the fingerprint the owner said "Not now" to.
func (d *DB) SnoozeSaved(id int64, fingerprint string) error {
	_, err := d.sql.Exec(`UPDATE saved SET snoozed = ? WHERE id = ?`, fingerprint, id)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
