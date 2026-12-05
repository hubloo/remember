-- When each machine last made a request, to the minute: the server records the first request of a
-- machine, then none of its requests for a minute, so that a burst of requests costs one write.
-- NULL for a machine that made none since it joined. Unix nanoseconds in UTC.
ALTER TABLE machines ADD COLUMN last_seen_at INTEGER;
