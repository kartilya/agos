-- Saved filters (action '') and rules (action set). The sentence is JSON.
CREATE TABLE saved (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  name     TEXT    NOT NULL,
  sentence TEXT    NOT NULL,
  action   TEXT    NOT NULL DEFAULT '',
  enabled  INTEGER NOT NULL DEFAULT 1,
  snoozed  TEXT    NOT NULL DEFAULT '',
  created  INTEGER NOT NULL
);
