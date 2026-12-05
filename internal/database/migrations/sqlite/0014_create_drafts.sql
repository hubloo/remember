-- The drafts: the facts found by the end of a session, waiting to be merged with the facts of their
-- place, each the row of one piece of work in the background. AUTOINCREMENT never gives the row of
-- a draft merged to another, so that the key of a piece of work never names two drafts. A draft
-- holds what its fact will: its place (level, and key of the organization or the project, empty at
-- the user level), its project (empty for none), its sources as a JSON array, and when it was found.
-- Times are Unix nanoseconds in UTC.
CREATE TABLE drafts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  statement TEXT NOT NULL,
  level TEXT NOT NULL,
  place_key TEXT NOT NULL,
  project_key TEXT NOT NULL,
  project_organization TEXT NOT NULL,
  project_name TEXT NOT NULL,
  nature TEXT NOT NULL,
  origin TEXT NOT NULL,
  why TEXT NOT NULL,
  sources TEXT NOT NULL CHECK (json_valid(sources)),
  created_at INTEGER NOT NULL
) STRICT;

-- Removing a person, and forgetting one of their entries, find their drafts without reading every
-- row.
CREATE INDEX drafts_by_person ON drafts (person_id);
