package sqlite_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func pragma(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	var value string
	require.NoError(t, db.QueryRowContext(t.Context(), "PRAGMA "+name).Scan(&value))
	return value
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
	require.NoError(t, os.WriteFile(path+"-shm", nil, 0o644))
	require.NoError(t, os.Chmod(path+"-shm", 0o644))

	open(t, path)

	assertOwnerOnly(t, dir)
}

func TestOpenSetsUpEachConnection(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	db.SetMaxIdleConns(0)

	for name, want := range map[string]string{
		"journal_mode": "wal", "journal_size_limit": "0", "synchronous": "2", "foreign_keys": "1",
		"busy_timeout": "60000", "secure_delete": "1", "temp_store": "2",
	} {
		assert.Equal(t, want, pragma(t, db, name), name)
	}
}

func TestAWALThatStartsOverIsCutToWhatItHolds(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	db := open(t, path)
	write(t, db)
	forget(t, db)
	// The checkpoints of SQLite itself copy the WAL into the database without cutting it, and the
	// next write starts it over.
	_, err := db.ExecContext(t.Context(), "PRAGMA wal_checkpoint(PASSIVE)")
	require.NoError(t, err)
	require.True(t, holds(t, path+"-wal"), "the WAL keeps the row once copied")

	_, err = db.ExecContext(t.Context(), "INSERT INTO kept (text) VALUES ('later')")
	require.NoError(t, err)

	assert.False(t, holds(t, path+"-wal"))
}

func TestEachConnectionSearchesTheFullTextWithFTS5(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "remember.db"))
	db.SetMaxIdleConns(0)
	_, err := db.ExecContext(t.Context(), "CREATE VIRTUAL TABLE probe USING fts5 (text)")
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), "INSERT INTO probe (text) VALUES ('the write lock'), ('a turn')")
	require.NoError(t, err)

	var found string
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT text FROM probe WHERE probe MATCH 'lock'").Scan(&found))

	assert.Equal(t, "the write lock", found)
}

func TestEveryFileOfTheFolderIsTheOwnersAfterAWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	db := open(t, filepath.Join(dir, "remember.db"))

	_, err := db.ExecContext(t.Context(), "CREATE TABLE probe (id INTEGER); INSERT INTO probe VALUES (1)")
	require.NoError(t, err)

	for _, file := range []string{"remember.db-wal", "remember.db-shm"} {
		_, err := os.Stat(filepath.Join(dir, file))
		require.NoError(t, err, file)
	}
	assertOwnerOnly(t, dir)
}

func TestTheSharedMemoryStaysTheOwnersWhenSQLiteCreatesItAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	db := open(t, filepath.Join(dir, "remember.db"))
	// With no idle connection, each statement closes the last one, which deletes the shared memory;
	// the next connection creates it again.
	db.SetMaxIdleConns(0)
	_, err := db.ExecContext(t.Context(), "CREATE TABLE probe (id INTEGER)")
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(dir, "remember.db-shm"))
	require.ErrorIs(t, err, os.ErrNotExist)

	conn, err := db.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = conn.ExecContext(t.Context(), "INSERT INTO probe VALUES (1)")
	require.NoError(t, err)

	assertOwnerOnly(t, dir)
}

func TestOpenRefusesAFileThatIsNotADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remember.db")
	require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("not a database ", 500)), 0o600))

	_, err := sqlite.Open(t.Context(), path)

	require.ErrorContains(t, err, "set up the connection")
}

func TestAWriteWaitingForTheLockGivesUpWhenItsContextEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remember.db")
	db := open(t, path)
	first, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Rollback() })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()

	second, err := db.BeginTx(ctx, nil)
	if err == nil {
		_ = second.Rollback()
	}

	require.Error(t, err)
	assert.Less(t, time.Since(start), 30*time.Second, "the busy timeout is a minute")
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
