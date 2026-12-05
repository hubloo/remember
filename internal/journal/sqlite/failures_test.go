package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/journal/sqlite"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var session = records.SessionKey{Agent: journal.ClaudeCode, ID: "s1"}

func TestTheRepositoriesOutsideUnitsOfWorkRefuseTheContextOfOne(t *testing.T) {
	conn := storesqlite.NewConn(sqlitetest.Open(t))
	traces, entries := sqlite.NewTraces(conn), sqlite.NewEntries(conn)
	ctx := store.ContextInTx(t.Context())

	for name, err := range errorsOf(ctx, traces, entries) {
		assert.ErrorIs(t, err, store.ErrNested, name)
	}
}

func TestTheRepositoriesReportADatabaseTheyCannotReach(t *testing.T) {
	db := sqlitetest.Open(t)
	conn := storesqlite.NewConn(db)
	traces, entries := sqlite.NewTraces(conn), sqlite.NewEntries(conn)
	require.NoError(t, db.Close())

	for name, err := range errorsOf(t.Context(), traces, entries) {
		require.Error(t, err, name)
		require.NotErrorIs(t, err, journal.ErrTraceNotFound, name)
		require.NotErrorIs(t, err, records.ErrNotFound, name)
	}
}

// errorsOf calls every method of traces and entries with ctx, on arguments that reach their
// statements, and returns their errors by name.
func errorsOf(ctx context.Context, traces journal.Traces, entries journal.Entries) map[string]error {
	errs := map[string]error{}
	_, errs["Traces.Add"] = traces.Add(ctx, 1, 1, journal.Trace{Session: session, Turn: 1})
	_, errs["Traces.Get"] = traces.Get(ctx, 1, 1)
	errs["Traces.Delete"] = traces.Delete(ctx, 1, 1)
	_, errs["Traces.Pending"] = traces.Pending(ctx, 1, session)
	_, errs["Traces.Due"] = traces.Due(ctx, 1)
	_, errs["Entries.Add"] = entries.Add(ctx, 1, journal.Entry{Genre: records.GenreChange, Line: "Changed."})
	_, errs["Entries.Get"] = entries.Get(ctx, 1, []int64{1})
	_, errs["Entries.OfTurns"] = entries.OfTurns(ctx, 1, session, 0, 1)
	_, errs["Entries.OfSessions"] = entries.OfSessions(ctx, 1, []records.SessionKey{session})
	_, _, errs["Entries.Find"] = entries.Find(ctx, 1, "", time.Unix(1, 0), "Changed.")
	errs["Entries.Update"] = entries.Update(ctx, 1, journal.Entry{ID: 1})
	errs["Entries.Delete"] = entries.Delete(ctx, 1, 1)
	return errs
}

func TestTheRepositoriesRefuseRowsTheyCannotRead(t *testing.T) {
	db := sqlitetest.Open(t)
	person := sqlitetest.AddPerson(t, db, "owner")
	conn := storesqlite.NewConn(db)
	traces, entries := sqlite.NewTraces(conn), sqlite.NewEntries(conn)
	trace, err := traces.Add(t.Context(), person, 7, journal.Trace{Session: session, Turn: 1})
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), "UPDATE traces SET trace = 'not json'")
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `INSERT INTO entries (id, person_id, agent, session_id, project_key,
		project_organization, project_name, genre, line, why, files, created_at)
		VALUES (5, ?, '', '', '', '', '', 'change', 'l', 'w', 'not json', 1)`, person)
	require.NoError(t, err)

	_, err = traces.Get(t.Context(), person, trace)
	require.ErrorContains(t, err, "decode a trace")
	_, err = entries.Get(t.Context(), person, []int64{5})
	require.ErrorContains(t, err, "decode the files of an entry")
}
