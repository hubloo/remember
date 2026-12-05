# Persistence

## Layout

- The repository interfaces live in their domain package (`internal/journal`, …), in our
  vocabulary; no SQL leaks out of them.
- The implementations live in a sub-package named after the engine (`internal/journal/sqlite`).
- The database itself is opened by `internal/database/<engine>`, and by the doctor to read alone
  beside the server (`OpenReadOnly`), which creates nothing, not even a WAL, and migrates nothing;
  the schema lives in `internal/database/migrations/<engine>/`, one SQL file per migration, applied in the
  order of their names and recorded in `schema_migrations`. A migration is committed alone:
  `feat(database): add the <snake_name> migration`. Two branches that each add one may take the
  same number: both apply, in the order of their whole names on a new database but in the order
  they landed on one migrated in between, so two migrations with the same number never depend on
  each other.
- Writes that must land together (a journal entry and the deletion of its raw trace) go through a
  unit of work, `store.Store.WithTx`, whose repositories share one transaction; `store.Store.Read`
  runs one that only reads, and holds no writer back. `fn` uses only the repositories bound to its
  `Tx` with the `ctx` it is given: a unit of work inside another, or a repository outside it, fails
  at once with `store.ErrNested` rather than waiting for the lock.
- `internal/store` knows no domain, so that adding a repository changes no file the domains share,
  and a domain that runs a unit of work imports the store without a cycle. The SQLite package of a
  domain builds each repository on a `storesqlite.Conn`: its statements, on the database outside
  units of work (`storesqlite.NewConn(db)`) or on the transaction of one, and `conn.IDs`, the
  identifiers on the same. A repository calls `conn.Outside(ctx)` before its statements: outside
  units of work, it refuses the `ctx` of one. What must follow its writes and never see them undone,
  as waking the work in the background that reads them, it gives `conn.Kept(fn)`, which runs `fn`
  once the unit of work is kept. For each repository a unit of work uses, the package gives Fx a
  `store.Repository[R]`, `fx.Supply(storesqlite.Bind(newEntries))`, where `newEntries` returns `R`,
  the interface of the repository in its domain; a repository that needs something of Fx is given
  by a constructor that takes it and returns the `store.Repository[R]`. The domain asks Fx for it
  and calls it with the `Tx` of its unit of work: `id, err := entries(tx).Add(ctx, personID, entry)`.
  The tests of a SQLite repository open their database with `sqlitetest.Open` and add its people
  with `sqlitetest.AddPerson`.

## SQLite

- `github.com/ncruces/go-sqlite3`, which needs no cgo and carries FTS5.
- One file in the data folder of the server (config.md), readable by its account only (`0600`), in
  WAL mode, `secure_delete` on, so that what a deletion frees is overwritten.
- `secure_delete` does not reach the write-ahead log, which keeps the pages from before a deletion
  until it is emptied: the server empties it every 30 seconds, when something was written to it
  since the last time (`wal_checkpoint(TRUNCATE)`), so that what a deletion frees lives in it at
  most that long while no reader holds it. A reader of the WAL holds a checkpoint back: the
  checkpoint waits a fraction of a second for the locks it needs, together, holding the writes back
  while it waits for the readers, then gives up, logged at debug level, and the next tick tries
  again; the server warns once of a WAL left written ten ticks in a row, and of any other failure.
  The copy into the database holds the writes back as well, for as long as it takes, which nothing
  cuts short.
  `journal_size_limit = 0` cuts the log, each time it starts over, to what it then holds, so that no
  page from before a deletion lives on past its end.
- SQLite has one write lock, which a transaction takes when it begins (`_txlock=immediate`). A write
  waits for it up to a minute (`busy_timeout`) or until its context ends. A unit of work keeps it a
  fraction of a second: the model calls happen outside any transaction, which only records their
  result. One that holds it, or waits for it, over a second is logged (`slow unit of work`), with
  the functions that ran it and nothing of what it wrote. The purge of the full-text index after a
  forget holds it as long as a rebuild of the index of every person takes, a second for twenty
  thousand documents, growing with the server: it runs in the background, and one that holds it,
  or waits for it, over a second is logged as a warning (`purge of the full-text index`), with the
  name of its work, `search.purge`.

## database/sql, not GORM

The repositories speak `database/sql` with hand-written SQL: their writes lean on the engine (an
identifier returned by `RETURNING`, a search index kept by triggers), which GORM would only pass
through as raw SQL, and its implicit behaviors would hide what a repository writes. A PostgreSQL
implementation brings its own SQL and migrations, and passes the same contract suites.

## Rules

- Every query is scoped to a person (`WHERE … person_id = ?`), proven by the contract suites. The
  administration alone reads across people, to list them and their machines; and the work in the
  background, to find what waits, which reads the person and the row of each alone, nothing they
  hold (`records.Job`). The purge of the full-text index is the one write across people: it writes
  the index of every person again from the table `documents`, and marks the ask of every person
  purged (`index_purges`), reading nothing else of theirs.
- **The people are the root** of everything the server keeps for them: the table `people`, whose ids
  are never reused, and every table scoped to a person declares
  `person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE`, indexed, so that removing a
  person removes all of it. A person id is an `int64` in Go. The people domain (`internal/person`)
  owns the repository over `people`, and adds the machines and the pairing codes in its own
  migrations. The one table outside the people is `job_attempts`, where the runner of the work in
  the background keeps the failures of each piece of work by its key: it holds nothing of what the
  work holds (memory.md). The one virtual table, `documents_fts`, the full text of the documents,
  holds no `person_id`: it reaches its person through `documents`, whose triggers keep it, and every
  query of it joins `documents` on the person.
- **One sequence of identifiers** for everything the agent sees (journal entries, session summaries,
  threads, facts): a plain number, never reused, so that `get 88123` needs no kind. The repository
  gives the identifiers; a record that comes with one is refused, so a caller can never probe the
  identifiers of another person. It takes each from `conn.IDs.Next(ctx, personID, kind)`, in the
  transaction that writes the record; the table `identifiers` keeps the person and the kind of each,
  which `tx.IDs().Kind` tells `get`. The kinds are those of `remember.v1.Kind`, declared in
  `internal/store`.
- Times are stored as Unix nanoseconds in UTC.
- A raw turn trace lives only until its journal entry is written (or the turn found trivial): the
  same unit of work writes the entry and deletes the trace.
- **Forgetting deletes for real**: the row, its place in the full-text index and its vector, and the
  same content in the entries it came from or produced, rewritten without it. A replaced fact is
  kept, out of the recap and the recall, still readable with `get`.
- The full-text index is an FTS5 table with external content, kept by triggers in the same
  transaction as its rows, with `secure-delete` on, so that a deletion overwrites the words it
  takes out. The keys of its pages keep the first letters of a word that began a page until the
  page is written again: the unit of work that deletes the last copy of what was forgotten (the
  forget, or the end of the rewrite it queued) asks for a purge (`index_purges`), which the work in
  the background runs once it is kept, with `rebuild`. `optimize` would not do: it leaves an index
  of one segment as it is.
- A vector is stored next to what it embeds, as the little-endian `float32` values of a `BLOB`,
  with the name of the model that made it: a vector of another model is never compared, and the
  server makes the missing ones again in the background when the model changes.
