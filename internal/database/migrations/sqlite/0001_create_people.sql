-- The people whose memory the server keeps: the root of every table that holds the memory of a
-- person, whose person_id references it, so that removing a person removes all they kept.
-- AUTOINCREMENT never gives the id of a removed person to another, so that nothing left that names
-- the first (a log line, a machine not yet told) ever names the second. Times are Unix nanoseconds
-- in UTC.
CREATE TABLE people (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL
) STRICT;
