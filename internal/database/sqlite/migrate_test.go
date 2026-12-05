package sqlite_test

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/migrations"
	"github.com/hubloo/remember/internal/database/sqlite"
)

func TestMigrateAppliesEachMigrationOnceInTheOrderOfTheirNames(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	// Each migration needs the one before it, whatever the order the folder lists them in.
	fsys := fstest.MapFS{
		"sqlite/0002_create_b.sql": {Data: []byte("CREATE TABLE b (a_id INTEGER REFERENCES a (id)); INSERT INTO b SELECT id FROM a")},
		"sqlite/0001_create_a.sql": {Data: []byte("CREATE TABLE a (id INTEGER PRIMARY KEY); INSERT INTO a VALUES (1)")},
		"sqlite/0003_fill_b.sql":   {Data: []byte("INSERT INTO a VALUES (2); INSERT INTO b VALUES (2)")},
		"sqlite/README.md":         {Data: []byte("not a migration")},
		"0000_elsewhere.sql":       {Data: []byte("not a migration either")},
	}

	first, err := sqlite.Migrate(t.Context(), db, fsys)
	require.NoError(t, err)
	second, err := sqlite.Migrate(t.Context(), db, fsys)
	require.NoError(t, err)

	assert.Equal(t, []string{"0001_create_a", "0002_create_b", "0003_fill_b"}, first)
	assert.Empty(t, second)
	var rows int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM b").Scan(&rows))
	assert.Equal(t, 2, rows, "each migration ran once")
	var recorded string
	require.NoError(t, db.QueryRowContext(t.Context(),
		"SELECT group_concat(version, ' ') FROM (SELECT version FROM schema_migrations ORDER BY applied_at, version)").Scan(&recorded))
	assert.Equal(t, "0001_create_a 0002_create_b 0003_fill_b", recorded)
}

func TestMigrateAppliesOnlyTheMigrationsTheDatabaseLacks(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	older := fstest.MapFS{"sqlite/0001_create_a.sql": {Data: []byte("CREATE TABLE a (id INTEGER)")}}
	_, err := sqlite.Migrate(t.Context(), db, older)
	require.NoError(t, err)
	newer := fstest.MapFS{
		"sqlite/0001_create_a.sql": older["sqlite/0001_create_a.sql"],
		"sqlite/0002_create_b.sql": {Data: []byte("CREATE TABLE b (id INTEGER)")},
	}

	applied, err := sqlite.Migrate(t.Context(), db, newer)

	require.NoError(t, err)
	assert.Equal(t, []string{"0002_create_b"}, applied)
}

func TestMigrateRefusesADatabaseANewerBuildMigrated(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	newer := fstest.MapFS{
		"sqlite/0001_fine.sql":  {Data: []byte("CREATE TABLE a (id INTEGER)")},
		"sqlite/0002_later.sql": {Data: []byte("CREATE TABLE b (id INTEGER)")},
	}
	_, err := sqlite.Migrate(t.Context(), db, newer)
	require.NoError(t, err)
	older := fstest.MapFS{
		"sqlite/0001_fine.sql":      newer["sqlite/0001_fine.sql"],
		"sqlite/0002_different.sql": {Data: []byte("CREATE TABLE c (id INTEGER)")},
	}

	applied, err := sqlite.Migrate(t.Context(), db, older)

	require.ErrorIs(t, err, sqlite.ErrUnknownMigration)
	require.ErrorContains(t, err, "0002_later")
	assert.Empty(t, applied)
	_, err = db.ExecContext(t.Context(), "SELECT * FROM c")
	require.Error(t, err, "nothing was applied")
}

func TestMigrateStopsAtABrokenMigrationAndKeepsNothingOfIt(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	fsys := fstest.MapFS{
		"sqlite/0001_fine.sql":   {Data: []byte("CREATE TABLE a (id INTEGER)")},
		"sqlite/0002_broken.sql": {Data: []byte("CREATE TABLE b (id INTEGER); CREATE TABLE c (")},
		"sqlite/0003_later.sql":  {Data: []byte("CREATE TABLE d (id INTEGER)")},
	}

	applied, err := sqlite.Migrate(t.Context(), db, fsys)

	require.ErrorContains(t, err, "apply the migration 0002_broken")
	assert.Equal(t, []string{"0001_fine"}, applied)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM schema_migrations").Scan(&count))
	assert.Equal(t, 1, count)
	for _, table := range []string{"b", "d"} {
		_, err = db.ExecContext(t.Context(), "SELECT * FROM "+table)
		require.Error(t, err, table)
	}
}

func TestMigrateFailsOnAClosedDatabase(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	require.NoError(t, db.Close())

	_, err := sqlite.Migrate(t.Context(), db, fstest.MapFS{})

	require.ErrorContains(t, err, "create the table of the migrations")
}

func TestMigrateFailsWhenTheMigrationsCannotBeListed(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))

	_, err := sqlite.Migrate(t.Context(), db, unlistable{})

	require.ErrorContains(t, err, "list the migrations")
}

func TestMigrateFailsWhenAMigrationCannotBeRead(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))

	_, err := sqlite.Migrate(t.Context(), db, unreadable{fstest.MapFS{"sqlite/0001_a.sql": {}}})

	require.ErrorContains(t, err, "read")
}

// unreadable lists its files but fails to read them.
type unreadable struct{ fstest.MapFS }

func (unreadable) ReadFile(string) ([]byte, error) { return nil, errors.New("unreadable") }

// unlistable fails to list its folders.
type unlistable struct{ fstest.MapFS }

func (unlistable) Glob(string) ([]string, error) { return nil, errors.New("unlistable") }

func TestTheMigrationsOfTheBuildApplyToANewDatabase(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	names, err := fs.Glob(migrations.SQLite, "sqlite/*.sql")
	require.NoError(t, err)
	require.NotEmpty(t, names)

	applied, err := sqlite.Migrate(t.Context(), db, migrations.SQLite)

	require.NoError(t, err)
	require.Len(t, applied, len(names))
	for i, name := range names {
		assert.Equal(t, strings.TrimSuffix(path.Base(name), ".sql"), applied[i])
	}
}
