-- The traces of the turns the machines sent, each pending until the journal writer turns it into a
-- journal entry, or finds its turn trivial, and deletes it in the same transaction. A trace is kept
-- as its machine sent it, secrets already removed, in the JSON of the repository of the journal
-- (trace), with the machine that sent it; its session keeps when the server received it. A turn of
-- a session of a person has one trace: a turn sent again changes nothing. AUTOINCREMENT never gives
-- the row of a trace deleted to another, so that the key of the work in the background that named
-- it never names a later trace.
CREATE TABLE traces (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  machine_id INTEGER NOT NULL,
  agent TEXT NOT NULL,
  session_id TEXT NOT NULL,
  turn_index INTEGER NOT NULL,
  trace TEXT NOT NULL,
  -- Leads with the person: removing a person, and counting the traces of a session, read it.
  UNIQUE (person_id, agent, session_id, turn_index)
) STRICT;
