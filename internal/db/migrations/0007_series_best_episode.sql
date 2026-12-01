-- A series' usual best copy is learned from its other episodes: the episode
-- that set the remembered best, and the best of every other episode, so an
-- episode being decided never counts as its own history.
ALTER TABLE series_best ADD COLUMN episode TEXT NOT NULL DEFAULT '';
ALTER TABLE series_best ADD COLUMN other_resolution TEXT NOT NULL DEFAULT '';
ALTER TABLE series_best ADD COLUMN other_hdr TEXT NOT NULL DEFAULT '';
