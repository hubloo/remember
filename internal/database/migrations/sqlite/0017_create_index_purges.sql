-- The purges of the full-text index the people wait for (docs/memory.md, forgetting): one row per
-- person who forgot something since the work in the background last purged it, written in the
-- unit of work that deletes the last copy of what was forgotten (the forget, or the end of the
-- rewrite it queued), so that a purge asked for outlives a stop of the server. id orders the rows,
-- the oldest first. A purge writes the index again for every person at once and marks every row
-- purged, so that the run of each other person drops its row without a rebuild of its own; a
-- forget after it marks the row of its person to purge again. It holds nothing of what the person
-- forgot.
CREATE TABLE index_purges (
  id INTEGER PRIMARY KEY,
  person_id INTEGER NOT NULL UNIQUE REFERENCES people (id) ON DELETE CASCADE,
  purged INTEGER NOT NULL DEFAULT 0 CHECK (purged IN (0, 1))
) STRICT;
