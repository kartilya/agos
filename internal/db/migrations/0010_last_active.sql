-- When Agos last saw each torrent moving data (a non-zero speed at a poll).
-- rtorrent keeps no such time, so it starts when Agos first sees the torrent move.
CREATE TABLE last_active (
  hash TEXT PRIMARY KEY,
  at   INTEGER NOT NULL
) WITHOUT ROWID;
