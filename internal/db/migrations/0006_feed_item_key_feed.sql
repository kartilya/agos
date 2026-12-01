-- The distinct (series key, feed) pairs are read from this index alone, without
-- touching the 100,000 or so stored items.
CREATE INDEX feed_item_key_feed ON feed_item(key, feed_id);
