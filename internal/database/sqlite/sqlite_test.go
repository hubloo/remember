package sqlite_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite"
)

func open(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// assertOwnerOnly checks the folder is 0700 and every file in it 0600.
func assertOwnerOnly(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, entry := range entries {
		info, err := entry.Info()
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), entry.Name())
	}
}

func TestOpenCreatesTheDatabaseAndItsFolderForTheirOwnerAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")

	open(t, filepath.Join(dir, "remember.db"))

	assertOwnerOnly(t, dir)
}

func TestOpenAcceptsAPathWithSpaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Application Support & 100% more")
	path := filepath.Join(dir, "a folder", "..", "remember.db")

	db := open(t, path)
	_, err := db.ExecContext(t.Context(), "CREATE TABLE probe (id INTEGER)")

	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(dir, "remember.db"))
	require.NoError(t, err)
}

func TestOpenTakesBackFilesLeftWider(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	path := filepath.Join(dir, "remember.db")
	require.NoError(t, open(t, path).Close())
	require.NoError(t, os.Chmod(dir, 0o755))
	require.NoError(t, os.Chmod(path, 0o644))

	open(t, path)

	assertOwnerOnly(t, dir)
}

func TestOpenFailsWhenTheFolderCannotBeCreated(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	_, err := sqlite.Open(t.Context(), filepath.Join(file, "server", "remember.db"))

	require.ErrorContains(t, err, "create the folder of the database")
}

func TestOpenFailsWhenTheDatabaseCannotBeCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remember.db")
	require.NoError(t, os.Mkdir(path, 0o700))

	_, err := sqlite.Open(t.Context(), path)

	require.ErrorContains(t, err, "create the database")
}

func TestATransactionTakesTheWriteLockWhenItBegins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remember.db")
	first, err := open(t, path).BeginTx(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Rollback() })
	// A connection of another pool that does not wait for the lock tells at once who holds it.
	conn, err := open(t, path).Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = conn.ExecContext(t.Context(), "PRAGMA busy_timeout = 0")
	require.NoError(t, err)

	second, err := conn.BeginTx(t.Context(), nil)
	if err == nil {
		_ = second.Rollback()
	}

	require.ErrorIs(t, err, sqlite3.BUSY)
}
