package db

// LastActive returns when each torrent was last seen moving data, by hash.
// Never nil.
func (d *DB) LastActive() (map[string]int64, error) {
	rows, err := d.sql.Query(`SELECT hash, at FROM last_active`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var h string
		var at int64
		if err := rows.Scan(&h, &at); err != nil {
			return nil, err
		}
		out[h] = at
	}
	return out, rows.Err()
}

// SaveLastActive stores the times in set and forgets the hashes in gone, in
// one transaction.
func (d *DB) SaveLastActive(set map[string]int64, gone []string) error {
	if len(set) == 0 && len(gone) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for h, at := range set {
		if _, err := tx.Exec(`INSERT INTO last_active (hash, at) VALUES (?, ?) ON CONFLICT(hash) DO UPDATE SET at = excluded.at`, h, at); err != nil {
			return err
		}
	}
	for _, h := range gone {
		if _, err := tx.Exec(`DELETE FROM last_active WHERE hash = ?`, h); err != nil {
			return err
		}
	}
	return tx.Commit()
}
