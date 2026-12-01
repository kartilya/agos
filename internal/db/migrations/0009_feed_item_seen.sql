-- OldestSeen, the daily prune (seen < ?) and FeedItems all filter on seen first.
CREATE INDEX feed_item_seen ON feed_item(seen);
