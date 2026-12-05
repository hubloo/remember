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
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/session/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

func TestModuleBindsTheRepositoriesToTheUnitsOfWork(t *testing.T) {
	var db *sql.DB
	var s store.Store
	var sessions store.Repository[session.Sessions]
	var receiver store.Repository[journal.Sessions]
	var summaries store.Repository[session.Summaries]
	var threads store.Repository[session.Threads]
	app := fxtest.New(t,
		fx.Supply(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), zerolog.Nop()),
		database.Module,
		storesqlite.Module,
		sqlite.Module,
		fx.Populate(&db, &s, &sessions, &receiver, &summaries, &threads),
	)
	app.RequireStart()
	defer app.RequireStop()
	ada := sqlitetest.AddPerson(t, db, "ada")

	require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		received, err := receiver(tx).Receive(ctx, ada, journal.Turn{Session: key, Index: 1, ReceivedAt: at})
		require.NoError(t, err)
		assert.True(t, received)
		_, err = summaries(tx).Add(ctx, ada, session.Summary{Session: key, Text: "Bound.", CreatedAt: at})
		require.NoError(t, err)
		_, err = threads(tx).Add(ctx, ada, session.Thread{Session: key, Subject: "Bound", Text: "Bound.", CreatedAt: at})
		return err
	}))
	require.NoError(t, s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		got, err := sessions(tx).Find(ctx, ada, key)
		assert.Equal(t, 1, got.TurnsReceived)
		return err
	}))
}
