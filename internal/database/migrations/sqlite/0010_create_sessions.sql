-- The sessions of the agents, each named by its person, its agent and the identifier its agent
-- gives it, made at its first turn. machine_id is the machine that sent that turn, and the project
-- that of that turn, its three columns empty for none; first_at and last_at are when the server
-- received its first turn and its last one. turns_received is the highest turn index the server
-- received, turns_ended the turns its last end covered (0 before its first end), end_asked the
-- turn count of the last end its agent asked for, until its end is written (0 for none). The
-- machine has no reference: a removed machine leaves the sessions it sent. AUTOINCREMENT never
-- gives the id of a session, which names its end as a work, to another. Times are Unix nanoseconds
-- in UTC.
CREATE TABLE sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  agent TEXT NOT NULL,
  session_id TEXT NOT NULL,
  machine_id INTEGER NOT NULL,
  project_key TEXT NOT NULL,
  project_organization TEXT NOT NULL,
  project_name TEXT NOT NULL,
  first_at INTEGER NOT NULL,
  last_at INTEGER NOT NULL,
  turns_received INTEGER NOT NULL,
  turns_ended INTEGER NOT NULL DEFAULT 0,
  end_asked INTEGER NOT NULL DEFAULT 0,
  UNIQUE (person_id, agent, session_id)
) STRICT;

-- The ends due are found among the sessions with a turn their last end did not cover, without
-- reading every session; the unique index above finds those of a person.
CREATE INDEX sessions_waiting_end ON sessions (last_at) WHERE turns_received > turns_ended;
