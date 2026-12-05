package sqlite_test

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/journal/sqlite"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

func TestModuleGivesTheRepositoriesBoundToAUnitOfWork(t *testing.T) {
	db := sqlitetest.Open(t)
	person := sqlitetest.AddPerson(t, db, "owner")
	var (
		traces  store.Repository[journal.Traces]
		entries store.Repository[journal.Entries]
	)
	app := fxtest.New(t, sqlite.Module, fx.Populate(&traces, &entries))
	app.RequireStart()
	t.Cleanup(app.RequireStop)
	s := storesqlite.New(db, zerolog.Nop())

	require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		_, err := traces(tx).Add(ctx, person, 7, journal.Trace{
			Session: records.SessionKey{Agent: journal.ClaudeCode, ID: "s1"}, Turn: 1,
		})
		require.NoError(t, err)
		_, err = entries(tx).Add(ctx, person, journal.Entry{Genre: records.GenreChange, Line: "Changed."})
		return err
	}))

	require.NoError(t, s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		due, err := traces(tx).Due(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, due, 1)
		return nil
	}))
}
