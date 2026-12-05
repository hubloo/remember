-- The machines paired with the server, each for one person, whose requests act for that person
-- alone. A machine is known by its public key, the DER of its SubjectPublicKeyInfo, which no other
-- machine holds. The server's own machine, which it makes for its owner at its first start and the
-- requests of its Unix socket act for, has none: the one machine without a key. A removed machine
-- keeps its row, for the records that name it, and its key, which never pairs again: removed_at
-- marks it, and its requests are refused from then on. AUTOINCREMENT never gives the id of a
-- machine to another. Times are Unix nanoseconds in UTC.
CREATE TABLE machines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  public_key BLOB UNIQUE,
  created_at INTEGER NOT NULL,
  removed_at INTEGER
) STRICT;

-- Removing a person finds their machines without reading every row.
CREATE INDEX machines_by_person ON machines (person_id);

-- The server has one machine of its own: every machine without a key indexes the same value.
CREATE UNIQUE INDEX machines_of_the_server ON machines (public_key IS NULL) WHERE public_key IS NULL;
