-- The attempts of the items of the work in the background whose last run failed or has not ended,
-- which the runner keeps until the item succeeds, so that a restart picks up where it was: how many
-- runs failed or never ended, the code of the last error, when the item may run again, and when it
-- was set aside. The one table outside the people: it holds the opaque key each work gives its item
-- and the code of an error, never its text, nothing of what a session holds. The runner drops the
-- attempts of an item waiting for its next try that its work no longer gives, and those of an item
-- set aside 30 days ago: the attempts of a person removed go with them, within 30 days. Times are
-- Unix nanoseconds in UTC.
CREATE TABLE job_attempts (
  work TEXT NOT NULL,
  item_key TEXT NOT NULL,
  attempts INTEGER NOT NULL,
  last_error_code TEXT NOT NULL,
  next_at INTEGER NOT NULL,
  -- NULL until the item is set aside.
  set_aside_at INTEGER,
  PRIMARY KEY (work, item_key)
) STRICT;

-- The doctor finds the items set aside without reading the attempts of every item.
CREATE INDEX job_attempts_set_aside ON job_attempts (set_aside_at) WHERE set_aside_at IS NOT NULL;
