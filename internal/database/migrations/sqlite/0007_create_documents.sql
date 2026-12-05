-- The index of the memory (docs/memory.md): one document per record of every kind, written by the
-- domain of the record in the unit of work that writes the record, which the full-text index and
-- the vectors follow. Its id is the id of its record, given by the sequence of identifiers, and
-- the rowid the full-text index keys its entries by. An empty project, organization, level, state
-- or session is none. live is 1 for a live record, 0 for a replaced or a contested fact or a
-- closed thread. Times are Unix nanoseconds in UTC.
CREATE TABLE documents (
  id INTEGER PRIMARY KEY,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  project TEXT NOT NULL,
  organization TEXT NOT NULL,
  level TEXT NOT NULL,
  state TEXT NOT NULL,
  session_agent TEXT NOT NULL,
  session_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  text TEXT NOT NULL,
  first_line TEXT NOT NULL,
  live INTEGER NOT NULL CHECK (live IN (0, 1))
) STRICT;

-- The documents of a person, the oldest first: removing a person, loading their vectors, finding
-- the documents still without one.
CREATE INDEX documents_by_person ON documents (person_id, created_at);

-- The documents of a project: the scopes, and the projects a person has written in.
CREATE INDEX documents_by_project ON documents (person_id, project);
