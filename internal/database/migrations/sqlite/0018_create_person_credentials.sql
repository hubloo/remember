-- The credentials each person gave the server for the work it does for them (docs/conventions/config.md,
-- the credentials of the people): one row per person and type of agent (claude-code). sealed holds
-- the key and the base URL together, sealed with AES-256-GCM under the key of the server and bound
-- to the person and the type of agent, never in clear; its random nonce tells the credentials of one
-- setting from those of any other, so that a failure of credentials replaced since marks nothing.
-- machine_id is the machine that gave them, whose removal forgets them. set_at is when they were
-- given; failed_at when they last failed, NULL when they have not since they were given or since
-- they last worked, failure why (a code of credential.Failure), and failures how many times in a
-- row, which hold the work of the person ever longer. Times are Unix nanoseconds in UTC.
CREATE TABLE person_credentials (
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  agent TEXT NOT NULL,
  machine_id INTEGER NOT NULL,
  sealed BLOB NOT NULL,
  set_at INTEGER NOT NULL,
  failed_at INTEGER,
  failure TEXT,
  failures INTEGER NOT NULL DEFAULT 0 CHECK (failures >= 0),
  PRIMARY KEY (person_id, agent),
  CHECK ((failures = 0) = (failed_at IS NULL) AND (failures = 0) = (failure IS NULL))
) STRICT;

-- Removing a machine finds the credentials it gave without reading every row.
CREATE INDEX person_credentials_by_machine ON person_credentials (machine_id);

-- A machine removed keeps its row (0003_create_machines.sql), and takes the credentials it gave
-- with it, in the unit of work that removes it: a machine lost or given away no longer pays for
-- the work of its person.
CREATE TRIGGER person_credentials_leave_with_their_machine
AFTER UPDATE OF removed_at ON machines
WHEN NEW.removed_at IS NOT NULL
BEGIN
  DELETE FROM person_credentials WHERE machine_id = NEW.id;
END;

-- A machine removed gives nothing: the statement that would write credentials it gave fails, so
-- that credentials given while their machine was removed, written after the removal, never
-- outlive it. An upsert runs both.
CREATE TRIGGER person_credentials_refuse_a_machine_removed
BEFORE INSERT ON person_credentials
WHEN EXISTS (SELECT 1 FROM machines WHERE id = NEW.machine_id AND removed_at IS NOT NULL)
BEGIN
  SELECT RAISE(ABORT, 'MACHINE_REMOVED');
END;

CREATE TRIGGER person_credentials_refuse_to_move_to_a_machine_removed
BEFORE UPDATE OF machine_id ON person_credentials
WHEN EXISTS (SELECT 1 FROM machines WHERE id = NEW.machine_id AND removed_at IS NOT NULL)
BEGIN
  SELECT RAISE(ABORT, 'MACHINE_REMOVED');
END;
