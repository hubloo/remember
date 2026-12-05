-- The summaries of the sessions, one per end of a session: what it did, in two to four sentences.
-- Its id comes from the one sequence of identifiers. The session and the machine are those of the
-- session, empty and 0 for a summary restored without them; the project, its three columns empty
-- for none. created_at is when the end was written, or the date a restore gave. Times are Unix
-- nanoseconds in UTC.
CREATE TABLE session_summaries (
  id INTEGER PRIMARY KEY,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  agent TEXT NOT NULL,
  session_id TEXT NOT NULL,
  machine_id INTEGER NOT NULL,
  project_key TEXT NOT NULL,
  project_organization TEXT NOT NULL,
  project_name TEXT NOT NULL,
  text TEXT NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;

-- The summaries of a session: its latest, and those a forget rewrites; and the person's alone.
CREATE INDEX session_summaries_by_session ON session_summaries (person_id, agent, session_id, created_at);

-- A restore finds the summary of a project and a date it holds already.
CREATE INDEX session_summaries_by_project ON session_summaries (person_id, project_key, created_at);
