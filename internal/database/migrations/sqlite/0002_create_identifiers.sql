-- The one sequence of identifiers of everything the agent sees: journal entries, session summaries,
-- threads, facts. AUTOINCREMENT never gives an identifier twice, even once its row is deleted with
-- the person it was given to. Each identifier records its person and the kind of the record it
-- names, so that `get` finds what an identifier is, among the records of its person alone.
CREATE TABLE identifiers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  kind TEXT NOT NULL
) STRICT;

-- Removing a person finds their identifiers without reading every row.
CREATE INDEX identifiers_by_person ON identifiers (person_id);
