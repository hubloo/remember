-- The rewrites waiting: once a record is forgotten, the records it came from or produced are
-- rewritten without it, in the background. Each row keeps the text of the forgotten record, field by
-- field (a JSON object), its kind and the session it came from (empty for none), until its last
-- record is rewritten, and no read but the rewrite reaches it; records holds the ids of the records
-- to rewrite, and drafts the rows of the drafts, which are not merged while a rewrite holds them,
-- each a JSON array. misses counts the runs the model failed, after which the rewrite forgets more.
-- AUTOINCREMENT never gives the row of a rewrite done to another, so that the key of a piece of work
-- never names two rewrites.
CREATE TABLE rewrites (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  forgotten_id INTEGER NOT NULL,
  forgotten_kind TEXT NOT NULL,
  forgotten_agent TEXT NOT NULL,
  forgotten_session TEXT NOT NULL,
  forgotten_fields TEXT NOT NULL CHECK (json_valid(forgotten_fields)),
  records TEXT NOT NULL CHECK (json_valid(records)),
  drafts TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(drafts)),
  misses INTEGER NOT NULL DEFAULT 0
) STRICT;

-- Removing a person finds their rewrites without reading every row.
CREATE INDEX rewrites_by_person ON rewrites (person_id);
