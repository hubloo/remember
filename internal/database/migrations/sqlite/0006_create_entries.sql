-- The journal entries: what one turn that is not trivial did. Each takes its id from the one
-- sequence of identifiers, in the transaction that writes it. Its session, its turn and its machine
-- are those of its trace: an entry restored without them has the empty session and NULL. Its
-- project is the zero project, three empty texts, for a session outside any. Its files are a JSON
-- array of the paths it is about, relative to the root of the project. Times are Unix nanoseconds
-- in UTC.
CREATE TABLE entries (
  id INTEGER PRIMARY KEY,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  agent TEXT NOT NULL,
  session_id TEXT NOT NULL,
  turn_index INTEGER,
  machine_id INTEGER,
  project_key TEXT NOT NULL,
  project_organization TEXT NOT NULL,
  project_name TEXT NOT NULL,
  genre TEXT NOT NULL,
  line TEXT NOT NULL,
  why TEXT NOT NULL,
  files TEXT NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;

-- The end of a session reads the entries of its turns, and forgetting those of its sessions; both
-- lead with the person, whom removing finds there.
CREATE INDEX entries_by_session ON entries (person_id, agent, session_id, turn_index);

-- A restore finds the entry it would write again by its project, its date and its line.
CREATE INDEX entries_by_date ON entries (person_id, project_key, created_at);
