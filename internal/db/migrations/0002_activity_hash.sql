-- Serves one torrent's story: its rows newest first, optionally by kind.
CREATE INDEX activity_hash_id ON activity (hash, id);
