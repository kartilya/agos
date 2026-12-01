-- The shadow record: what each rule picked, and what was removed without it.
CREATE TABLE rule_pick (
  rule_id  INTEGER NOT NULL,
  hash     TEXT    NOT NULL,
  name     TEXT    NOT NULL,
  size     INTEGER NOT NULL DEFAULT 0,
  picked   INTEGER NOT NULL DEFAULT 0, -- when the rule first picked it; 0 = never picked (a miss)
  gone     INTEGER NOT NULL DEFAULT 0, -- when it left rtorrent's list; 0 = still there
  PRIMARY KEY (rule_id, hash)
);
