CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE activity (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    at     INTEGER NOT NULL,
    kind   TEXT NOT NULL,
    hash   TEXT NOT NULL DEFAULT '',
    name   TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT ''
);
-- The primary key serves the unfiltered newest-first query; this one serves
-- the kind-filtered one.
CREATE INDEX activity_kind_id ON activity (kind, id);

CREATE TABLE added (
    hash TEXT PRIMARY KEY,
    at   INTEGER NOT NULL
);

CREATE TABLE problem (
    kind   TEXT NOT NULL,
    hash   TEXT NOT NULL DEFAULT '',
    name   TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    since  INTEGER NOT NULL,
    PRIMARY KEY (kind, hash)
);

CREATE TABLE "user" (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    name      TEXT NOT NULL UNIQUE COLLATE NOCASE,
    pass_hash TEXT NOT NULL
);

CREATE TABLE session (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES "user" (id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);
CREATE INDEX session_expires ON session (expires_at);
