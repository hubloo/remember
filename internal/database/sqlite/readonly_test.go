package sqlite_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite"
)

func TestOpenReadOnlyReadsWhatTheServerWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server", "remember.db")
	server := open(t, path)
	_, err := server.ExecContext(t.Context(), "CREATE TABLE kept (word TEXT); INSERT INTO kept VALUES ('first')")
	require.NoError(t, err)

	db, err := sqlite.OpenReadOnly(t.Context(), path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = server.ExecContext(t.Context(), "INSERT INTO kept VALUES ('second')")
	require.NoError(t, err)

	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM kept").Scan(&count))
	assert.Equal(t, 2, count, "what the server wrote since")
	_, err = db.ExecContext(t.Context(), "INSERT INTO kept VALUES ('third')")
	require.Error(t, err, "a database read alone")
}

func TestOpenReadOnlyReadsADatabaseNoServerHolds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server", "remember.db")
	server := open(t, path)
	_, err := server.ExecContext(t.Context(), "CREATE TABLE kept (word TEXT); INSERT INTO kept VALUES ('first')")
	require.NoError(t, err)
	require.NoError(t, server.Close())

	db, err := sqlite.OpenReadOnly(t.Context(), path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM kept").Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, db.Close())
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no WAL made")
	assert.Equal(t, "remember.db", entries[0].Name())
}

func TestOpenReadOnlyCreatesNoDatabase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	_, err := sqlite.OpenReadOnly(t.Context(), filepath.Join(dir, "remember.db"))

	require.ErrorIs(t, err, fs.ErrNotExist)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestOpenReadOnlyRefusesAFileThatIsNoDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	require.NoError(t, os.WriteFile(path, []byte("not a database, not at all, and long enough to tell"), 0o600))

	_, err := sqlite.OpenReadOnly(t.Context(), path)

	require.ErrorContains(t, err, "not a database")
}
