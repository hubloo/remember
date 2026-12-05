package sqlite_test

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/database/sqlite"
)

// start starts an app of the module on the database at path, logging to logs, and returns its
// error.
func start(t *testing.T, path string, logs *bytes.Buffer) error {
	t.Helper()
	app := fx.New(
		fx.Supply(sqlite.Path(path), zerolog.New(logs)),
		sqlite.Module,
		fx.NopLogger,
	)
	if err := app.Err(); err != nil {
		return err
	}
	if err := app.Start(t.Context()); err != nil {
		return err
	}
	return app.Stop(t.Context())
}

func TestModuleOpensAndMigratesTheDatabaseAtStart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	var logs bytes.Buffer
	var db *sql.DB
	app := fxtest.New(t,
		fx.Supply(sqlite.Path(filepath.Join(dir, "remember.db")), zerolog.New(&logs)),
		sqlite.Module,
		fx.Populate(&db),
	)
	app.RequireStart()

	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM people").Scan(&count))
	app.RequireStop()

	require.Error(t, db.PingContext(t.Context()), "the database closes when the server stops")
	assert.Contains(t, logs.String(), `"message":"database migrated"`)
	assert.Contains(t, logs.String(), "0001_create_people")
	assertOwnerOnly(t, dir)
}

func TestModuleMigratesOnlyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remember.db")
	require.NoError(t, start(t, path, &bytes.Buffer{}))
	var logs bytes.Buffer

	require.NoError(t, start(t, path, &logs))

	assert.Empty(t, logs.String())
}

func TestModuleFailsWhenTheFolderCannotBeCreated(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	err := start(t, filepath.Join(file, "server", "remember.db"), &bytes.Buffer{})

	require.ErrorContains(t, err, "create the folder of the database")
}

func TestModuleFailsOnAFileThatIsNotADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remember.db")
	require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte("not a database "), 500), 0o600))

	err := start(t, path, &bytes.Buffer{})

	require.ErrorContains(t, err, "open the database")
}

func TestModuleFailsOnABrokenSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remember.db")
	db := open(t, path)
	_, err := db.ExecContext(t.Context(), "CREATE TABLE people (id TEXT)")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	err = start(t, path, &bytes.Buffer{})

	require.ErrorContains(t, err, "0001_create_people")
}
