package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/store/sqlite"
)

func TestModuleGivesTheStoreAndTheRepositoriesOfTheDomainsTheirUnitsOfWork(t *testing.T) {
	var db *sql.DB
	var s store.Store
	var bound store.Repository[Notes]
	app := fxtest.New(t,
		fx.Supply(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), zerolog.Nop()),
		database.Module,
		sqlite.Module,
		// The module of a domain of the tests.
		fx.Module("notes.sqlite", fx.Supply(sqlite.Bind(newNotes))),
		fx.Populate(&db, &s, &bound),
	)
	app.RequireStart()
	defer app.RequireStop()
	_, err := db.ExecContext(t.Context(), notesSchema)
	require.NoError(t, err)
	owner := sqlitetest.AddPerson(t, db, "owner")

	err = s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		_, err := bound(tx).Add(ctx, owner)
		return err
	})

	require.NoError(t, err)
	require.NoError(t, s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		count, err := bound(tx).Count(ctx, owner)
		assert.Equal(t, 1, count)
		return err
	}))
}
