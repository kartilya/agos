package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const maxActivityLimit = 500

// Activity is one entry in the activity log.
type Activity struct {
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	Kind   string `json:"kind"`
	Hash   string `json:"hash"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// Problem is a persisted "Waiting for you" item, keyed by (Kind, Hash). Hash
// is empty for a problem not tied to a torrent, such as low disk space.
type Problem struct {
	Kind   string `json:"kind"`
	Hash   string `json:"hash"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
	Since  int64  `json:"since"`
}

// Get returns the setting for key; ok is false when it is not set.
func (d *DB) Get(key string) (value string, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// GetDefault returns the setting for key, or def when it is missing or cannot
// be read.
func (d *DB) GetDefault(key, def string) string {
	v, ok, err := d.Get(key)
	if err != nil || !ok {
		return def
	}
	return v
}

// ListSettings returns every setting whose key starts with prefix.
func (d *DB) ListSettings(prefix string) (map[string]string, error) {
	rows, err := d.sql.Query(`SELECT key, value FROM settings WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// DeleteSetting removes a setting; removing one that isn't there is not an error.
func (d *DB) DeleteSetting(key string) error {
	_, err := d.sql.Exec(`DELETE FROM settings WHERE key = ?`, key)
	return err
}

// Set stores a setting, replacing any earlier value.
func (d *DB) Set(key, value string) error {
	_, err := d.sql.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// AddActivity appends an entry and returns its ID. A zero At means now.
func (d *DB) AddActivity(a Activity) (int64, error) {
	if a.At == 0 {
		a.At = time.Now().Unix()
	}
	res, err := d.sql.Exec(`INSERT INTO activity (at, kind, hash, name, detail) VALUES (?, ?, ?, ?, ?)`,
		a.At, a.Kind, a.Hash, a.Name, a.Detail)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListActivity returns entries newest first. before is an activity ID: only
// entries with a smaller ID are returned, and 0 means from the newest. An
// empty kinds means every kind. limit is capped at 500.
func (d *DB) ListActivity(before int64, limit int, kinds []string) ([]Activity, error) {
	return d.ListActivityFor("", before, limit, kinds)
}

// ListActivityFor is ListActivity limited to one torrent's entries. An empty
// hash means every torrent; a hash nothing was logged for gives an empty list.
func (d *DB) ListActivityFor(hash string, before int64, limit int, kinds []string) ([]Activity, error) {
	if limit <= 0 || limit > maxActivityLimit {
		limit = maxActivityLimit
	}
	q := `SELECT id, at, kind, hash, name, detail FROM activity WHERE 1=1`
	var args []any
	if hash != "" {
		q += ` AND hash = ?`
		args = append(args, hash)
	}
	if before > 0 {
		q += ` AND id < ?`
		args = append(args, before)
	}
	if len(kinds) > 0 {
		q += ` AND kind IN (?` + strings.Repeat(`,?`, len(kinds)-1) + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.ID, &a.At, &a.Kind, &a.Hash, &a.Name, &a.Detail); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// MarkAdded records that Agos added the torrent. Marking twice keeps the first time.
func (d *DB) MarkAdded(hash string, at int64) error {
	_, err := d.sql.Exec(`INSERT OR IGNORE INTO added (hash, at) VALUES (?, ?)`, hash, at)
	return err
}

// WasAdded reports whether Agos added the torrent.
func (d *DB) WasAdded(hash string) (bool, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM added WHERE hash = ?`, hash).Scan(&n)
	return n > 0, err
}

// UpsertProblem inserts a problem, or updates the name and reason of the one
// with the same (Kind, Hash) while keeping its first Since.
func (d *DB) UpsertProblem(p Problem) error {
	_, err := d.sql.Exec(`INSERT INTO problem (kind, hash, name, reason, since) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(kind, hash) DO UPDATE SET name = excluded.name, reason = excluded.reason`,
		p.Kind, p.Hash, p.Name, p.Reason, p.Since)
	return err
}

// ResolveProblem removes the problem; resolving one that isn't open is not an error.
func (d *DB) ResolveProblem(kind, hash string) error {
	_, err := d.sql.Exec(`DELETE FROM problem WHERE kind = ? AND hash = ?`, kind, hash)
	return err
}

// OpenProblems returns every open problem, oldest first.
func (d *DB) OpenProblems() ([]Problem, error) {
	rows, err := d.sql.Query(`SELECT kind, hash, name, reason, since FROM problem ORDER BY since, kind, hash`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Problem{}
	for rows.Next() {
		var p Problem
		if err := rows.Scan(&p.Kind, &p.Hash, &p.Name, &p.Reason, &p.Since); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreateUser adds a user. Names are unique, ignoring case.
func (d *DB) CreateUser(name, passHash string) (int64, error) {
	res, err := d.sql.Exec(`INSERT INTO "user" (name, pass_hash) VALUES (?, ?)`, name, passHash)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UserByName finds a user by name, ignoring case.
func (d *DB) UserByName(name string) (id int64, passHash string, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT id, pass_hash FROM "user" WHERE name = ?`, name).Scan(&id, &passHash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return id, passHash, true, nil
}

// UserName returns the name of the user with the ID; ok is false when there is none.
func (d *DB) UserName(id int64) (name string, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT name FROM "user" WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return name, true, nil
}

// UserCount returns how many users exist.
func (d *DB) UserCount() (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM "user"`).Scan(&n)
	return n, err
}

// SetPassword replaces a user's password hash.
func (d *DB) SetPassword(id int64, passHash string) error {
	_, err := d.sql.Exec(`UPDATE "user" SET pass_hash = ? WHERE id = ?`, passHash, id)
	return err
}

// CreateSession stores a session by the hash of its token; the token itself is never stored.
func (d *DB) CreateSession(tokenHash string, userID int64, expiresAt int64) error {
	_, err := d.sql.Exec(`INSERT INTO session (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expiresAt)
	return err
}

// SessionUser returns the session's user; ok is false when it is unknown or expired at now.
func (d *DB) SessionUser(tokenHash string, now int64) (userID int64, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT user_id FROM session WHERE token_hash = ? AND expires_at > ?`,
		tokenHash, now).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return userID, true, nil
}

// DeleteSession removes one session.
func (d *DB) DeleteSession(tokenHash string) error {
	_, err := d.sql.Exec(`DELETE FROM session WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteExpiredSessions removes every session that has expired at now.
func (d *DB) DeleteExpiredSessions(now int64) error {
	_, err := d.sql.Exec(`DELETE FROM session WHERE expires_at <= ?`, now)
	return err
}

// ActivitySince returns every entry of the given kinds (any kind when empty)
// at or after the Unix time since, oldest first.
// CountActivity counts the entries of each of the given kinds with from <= at <= to.
func (d *DB) CountActivity(from, to int64, kinds []string) (map[string]int, error) {
	out := map[string]int{}
	if len(kinds) == 0 {
		return out, nil
	}
	q := `SELECT kind, COUNT(*) FROM activity WHERE at >= ? AND at <= ? AND kind IN (?` + strings.Repeat(`,?`, len(kinds)-1) + `) GROUP BY kind`
	args := []any{from, to}
	for _, k := range kinds {
		args = append(args, k)
	}
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

func (d *DB) ActivitySince(since int64, kinds []string) ([]Activity, error) {
	q := `SELECT id, at, kind, hash, name, detail FROM activity WHERE at >= ?`
	args := []any{since}
	if len(kinds) > 0 {
		q += ` AND kind IN (?` + strings.Repeat(`,?`, len(kinds)-1) + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	q += ` ORDER BY id`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.ID, &a.At, &a.Kind, &a.Hash, &a.Name, &a.Detail); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// PasswordHash returns a user's password hash; ok is false when there is no such user.
func (d *DB) PasswordHash(id int64) (passHash string, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT pass_hash FROM "user" WHERE id = ?`, id).Scan(&passHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return passHash, true, nil
}

// SetPasswordKeepingSession replaces a user's password hash and, in the same
// transaction, ends every session of that user except the one with keepToken.
func (d *DB) SetPasswordKeepingSession(id int64, passHash, keepToken string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE "user" SET pass_hash = ? WHERE id = ?`, passHash, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session WHERE user_id = ? AND token_hash <> ?`, id, keepToken); err != nil {
		return err
	}
	return tx.Commit()
}
