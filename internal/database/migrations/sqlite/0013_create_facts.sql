-- The facts: what is worth knowing in later sessions (docs/memory.md). The id of a fact is given by
-- the one sequence of identifiers. Its place is its level and, for the organization and project
-- levels, the key of the organization or of the project (empty at the user level); the project it
-- was written in is kept apart, empty for none. Its sources are the ids of the journal entries it
-- came from, a JSON array, which a forgotten entry leaves. A replaced fact is kept, readable by its
-- id: replaced_by names the fact that replaced it, NULL for none and once that fact is forgotten.
-- Times are Unix nanoseconds in UTC.
CREATE TABLE facts (
  id INTEGER PRIMARY KEY,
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
  state TEXT NOT NULL,
  replaced_by INTEGER,
  created_at INTEGER NOT NULL
) STRICT;

-- The recap reads the active facts of a place, and removing a person finds their facts.
CREATE INDEX facts_by_place ON facts (person_id, level, place_key, state);

-- A restore finds the fact it brought already by its project, its date and its statement.
CREATE INDEX facts_by_project ON facts (person_id, project_key, created_at);
