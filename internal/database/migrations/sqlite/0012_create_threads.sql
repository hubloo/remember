-- The threads, what a session left undone on one subject: its subject and its text. Its id comes
-- from the one sequence of identifiers. The session, the machine and the project are those of the
-- session that left it, empty and 0 for a thread restored without them; created_at is when the end
-- that left it was written, or the date a restore gave. A thread stays open until a later session
-- of its project closes it: closed is 1 from then on, and closed_by_agent and closed_by_session
-- name that session, empty while it is open. Times are Unix nanoseconds in UTC.
CREATE TABLE threads (
  id INTEGER PRIMARY KEY,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  agent TEXT NOT NULL,
  session_id TEXT NOT NULL,
  machine_id INTEGER NOT NULL,
  project_key TEXT NOT NULL,
  project_organization TEXT NOT NULL,
  project_name TEXT NOT NULL,
  subject TEXT NOT NULL,
  text TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  closed INTEGER NOT NULL DEFAULT 0 CHECK (closed IN (0, 1)),
  closed_by_agent TEXT NOT NULL DEFAULT '',
  closed_by_session TEXT NOT NULL DEFAULT ''
) STRICT;

-- The open threads of a project, the most recent first, and the thread of a project and a date a
-- restore holds already; and the person's alone.
CREATE INDEX threads_by_project ON threads (person_id, project_key, created_at);

-- The threads a session left, which a forget rewrites.
CREATE INDEX threads_by_session ON threads (person_id, agent, session_id);
