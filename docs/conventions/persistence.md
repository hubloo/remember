# Persistence

## Layout

- The repository interfaces live in their domain package (`internal/journal`, …), in our
  vocabulary; no SQL leaks out of them.
- The implementations live in a sub-package named after the engine (`internal/journal/sqlite`).
- The database itself is opened by `internal/database/<engine>`; the schema lives in
  `internal/database/migrations/<engine>/`, one SQL file per migration, applied in the order of
  their names and recorded in `schema_migrations`. A migration is committed alone:
  `feat(database): add the <snake_name> migration`.
- Writes that must land together (a journal entry and the deletion of its raw trace) go through a
  unit of work, `store.Store.WithTx`, whose repositories share one transaction. `fn` uses only the
  repositories of its `Tx` with the `ctx` it is given: a unit of work inside another, or a
  repository outside it, fails at once with `store.ErrNested` rather than waiting for the lock.

## SQLite

- `github.com/ncruces/go-sqlite3`, which needs no cgo and carries FTS5.
- One file in the data folder of the server (config.md), readable by its account only (`0600`), in
  WAL mode, `secure_delete` on, so that what a deletion frees is overwritten.
- SQLite has one write lock, which a transaction takes when it begins (`_txlock=immediate`). A write
  waits for it up to a minute (`busy_timeout`) or until its context ends. A unit of work keeps it a
  fraction of a second: the model calls happen outside any transaction, which only records their
  result.

## database/sql, not GORM

The repositories speak `database/sql` with hand-written SQL: their writes lean on the engine (an
identifier returned by `RETURNING`, a search index kept by triggers), which GORM would only pass
through as raw SQL, and its implicit behaviors would hide what a repository writes. A PostgreSQL
implementation brings its own SQL and migrations, and passes the same contract suites.

## Rules

- Every query is scoped to a person (`WHERE … person_id = ?`), proven by the contract suites. The
  administration alone reads across people: to list them and their machines.
- **One sequence of identifiers** for everything the agent sees (journal entries, session summaries,
  threads, facts): a plain number, never reused, so that `get 88123` needs no kind. The repository
  gives the identifiers; a record that comes with one is refused, so a caller can never probe the
  identifiers of another person.
- Times are stored as Unix nanoseconds in UTC.
- A raw turn trace lives only until its journal entry is written (or the turn found trivial): the
  same unit of work writes the entry and deletes the trace.
- **Forgetting deletes for real**: the row, its place in the full-text index and its vector, and the
  same content in the entries it came from or produced, rewritten without it. A replaced fact is
  kept, out of the recap and the recall, still readable with `get`.
- The full-text index is an FTS5 table with external content, kept by triggers in the same
  transaction as its rows.
- A vector is stored next to what it embeds, as the little-endian `float32` values of a `BLOB`,
  with the name of the model that made it: a vector of another model is never compared, and the
  server makes the missing ones again in the background when the model changes.
