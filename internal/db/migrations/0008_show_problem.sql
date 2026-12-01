-- Why a show was paused by Agos rather than by the owner (its only feed was
-- removed), shown until the owner edits the show.
ALTER TABLE show ADD COLUMN problem TEXT NOT NULL DEFAULT '';
