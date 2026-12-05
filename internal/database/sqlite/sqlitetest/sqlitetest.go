// Package sqlitetest gives the tests of the SQLite repositories a migrated database of their own.
package sqlitetest

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/migrations"
	"github.com/hubloo/remember/internal/database/sqlite"
)

// The file of a database migrated once for the whole test binary, by the first test that opens
// one. The migrations, each a transaction synced to the disk, would take most of the time of a
// test of a repository, and the race detector makes them many times slower: a copy of their result
// takes a fraction of it.
var (
	once     sync.Once
	template []byte
)

// Open returns a new migrated database in a temporary folder of the test, closed when the test
// ends.
func Open(t *testing.T) *sql.DB {
	t.Helper()
	once.Do(func() { template = migrate(t) })
	require.NotNil(t, template, "the migrations failed in the first test that opened a database")
	path := filepath.Join(t.TempDir(), "remember.db")
	require.NoError(t, os.WriteFile(path, template, 0o600))
	db, err := sqlite.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// AddPerson adds a person named name to db and returns their id: the tests of a repository scope
// their records to people without writing into the table of the people, which the people domain
// owns.
func AddPerson(t *testing.T, db *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRowContext(t.Context(),
		"INSERT INTO people (name, created_at) VALUES (?, 0) RETURNING id", name).Scan(&id))
	return id
}

// migrate returns the file of a new database once migrated.
func migrate(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "template.db")
	db, err := sqlite.Open(t.Context(), path)
	require.NoError(t, err)
	_, err = sqlite.Migrate(t.Context(), db, migrations.SQLite)
	require.NoError(t, err)
	// The last connection that closes moves the WAL into the file and removes it: the file alone
	// holds the database.
	require.NoError(t, db.Close())
	file, err := os.ReadFile(filepath.Clean(path))
	require.NoError(t, err)
	return file
}
