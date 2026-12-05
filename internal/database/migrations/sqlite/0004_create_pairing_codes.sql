-- The pairing codes the administration made, each for one person, for whom the machine that joins
-- with it is paired. A code is kept as the SHA-256 of its secret alone, never in clear. It serves
-- once (used_at), until it expires (expires_at), and its wrong secrets are counted
-- (failed_attempts), so that a code guessed at is burnt. Its id is the identifier the code
-- carries, random so that nobody names a code they were not given. Times are Unix nanoseconds in
-- UTC.
CREATE TABLE pairing_codes (
  id TEXT PRIMARY KEY,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  secret_sha256 BLOB NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER,
  failed_attempts INTEGER NOT NULL DEFAULT 0
) STRICT;

-- Removing a person finds their codes without reading every row.
CREATE INDEX pairing_codes_by_person ON pairing_codes (person_id);
