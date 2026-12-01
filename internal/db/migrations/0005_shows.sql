-- Following shows from RSS feeds: the feeds, every item seen on them, the shows
-- the owner follows, what Agos remembers of each series' usual best copy, and
-- every grab (by Agos, or imported from ruTorrent's history).
CREATE TABLE feed (id INTEGER PRIMARY KEY, name TEXT NOT NULL, url TEXT NOT NULL, label TEXT NOT NULL DEFAULT '',
  every INTEGER NOT NULL DEFAULT 300, enabled INTEGER NOT NULL DEFAULT 1,
  checked INTEGER NOT NULL DEFAULT 0, ok INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL);
CREATE TABLE feed_item (id INTEGER PRIMARY KEY, feed_id INTEGER NOT NULL REFERENCES feed(id) ON DELETE CASCADE,
  guid TEXT NOT NULL, title TEXT NOT NULL, link TEXT NOT NULL, published INTEGER NOT NULL, seen INTEGER NOT NULL,
  key TEXT NOT NULL, episode TEXT NOT NULL, UNIQUE(feed_id, guid));
CREATE INDEX feed_item_key ON feed_item(key, seen);
CREATE TABLE show (id INTEGER PRIMARY KEY, name TEXT NOT NULL, spec TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
  created INTEGER NOT NULL, source TEXT NOT NULL DEFAULT '');
CREATE TABLE series_best (key TEXT PRIMARY KEY, title TEXT NOT NULL, resolution TEXT NOT NULL, hdr TEXT NOT NULL, seen INTEGER NOT NULL);
CREATE TABLE grab (id INTEGER PRIMARY KEY, show_id INTEGER NOT NULL DEFAULT 0, episode TEXT NOT NULL DEFAULT '',
  item_id INTEGER NOT NULL DEFAULT 0, link TEXT NOT NULL DEFAULT '', hash TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
  at INTEGER NOT NULL, state TEXT NOT NULL, tries INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'agos');
CREATE INDEX grab_show ON grab(show_id, episode);
CREATE INDEX grab_link ON grab(link);
CREATE INDEX grab_hash ON grab(hash);
