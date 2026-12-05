package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/searchtest"
	"github.com/hubloo/remember/internal/search/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var errFailure = errors.New("failure")

// open returns the repositories of the index on a new database, with two people.
func open(t *testing.T) searchtest.Repositories {
	t.Helper()
	f := newFixture(t)
	f.Other = sqlitetest.AddPerson(t, f.db, "other")
	return f.Repositories
}

// fixture is a database with the repositories of the index and a person, its owner, and the wakes
// of the work in the background its documents asked for.
type fixture struct {
	searchtest.Repositories
	db    *sql.DB
	wakes *wakes
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db := sqlitetest.Open(t)
	w := &wakes{counts: map[string]int{}}
	return fixture{db: db, wakes: w, Repositories: searchtest.Repositories{
		Store:     storesqlite.New(db, zerolog.Nop()),
		Documents: sqlite.BindDocuments(w),
		Index:     sqlite.NewIndex(db, zerolog.Nop()),
		Vectors:   sqlite.NewVectors(db),
		Ledger:    jobssqlite.NewLedger(db),
		Owner:     sqlitetest.AddPerson(t, db, "owner"),
	}}
}

// wakes is a jobs.Waker that counts the wakes of each work.
type wakes struct {
	mu     sync.Mutex
	counts map[string]int
}

func (w *wakes) Wake(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.counts[name]++
}

// of returns how many times the work name was woken.
func (w *wakes) of(name string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.counts[name]
}

// put writes the document of a new journal entry of the owner with text, and returns its id.
func (f fixture) put(t *testing.T, text string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		id, err = tx.IDs().Next(ctx, f.Owner, store.KindJournalEntry)
		require.NoError(t, err)
		return f.Documents(tx).Put(ctx, f.Owner, search.Document{
			ID: id, Kind: store.KindJournalEntry, CreatedAt: time.Unix(1_800_000_000, 0), Text: text, FirstLine: text, Live: true,
		})
	}))
	return id
}

// terms returns how many documents the full-text index holds each of terms in, read from the index
// itself rather than through the documents.
func (f fixture) terms(t *testing.T, terms ...string) map[string]int {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(), "CREATE VIRTUAL TABLE IF NOT EXISTS temp.terms USING fts5vocab (main, documents_fts, row)")
	require.NoError(t, err)
	counts := map[string]int{}
	for _, term := range terms {
		var count int
		err := f.db.QueryRowContext(t.Context(), "SELECT coalesce(sum(doc), 0) FROM temp.terms WHERE term = ?", term).Scan(&count)
		require.NoError(t, err)
		counts[term] = count
	}
	return counts
}

// loosen replaces the tables of the index by tables without STRICT nor NOT NULL, which stand for
// rows the build cannot read.
func (f fixture) loosen(t *testing.T) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(), "DROP TABLE vectors; DROP TABLE documents_fts; DROP TABLE documents; "+
		"CREATE TABLE documents (id INTEGER PRIMARY KEY, person_id, kind, project, organization, level, state, "+
		"session_agent, session_id, created_at, text, first_line, live); "+
		"CREATE TABLE vectors (document_id, person_id, model, vector); "+
		"INSERT INTO documents VALUES (1, NULL, 'fact', 'p', NULL, '', '', '', '', 'not a time', NULL, '', 1)")
	require.NoError(t, err)
	_, err = f.db.ExecContext(t.Context(),
		"INSERT INTO documents VALUES (2, ?, 'fact', 'p', NULL, '', '', '', '', 'not a time', NULL, '', 1)", f.Owner)
	require.NoError(t, err)
	_, err = f.db.ExecContext(t.Context(), "INSERT INTO vectors VALUES (2, ?, 'bge-m3', x'00000000')", f.Owner)
	require.NoError(t, err)
}
