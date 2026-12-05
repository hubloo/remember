package sqlitetest_test

import (
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/migrations"
	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
)

func TestOpenGivesEachTestAMigratedDatabaseOfItsOwn(t *testing.T) {
	names, err := fs.Glob(migrations.SQLite, "sqlite/*.sql")
	require.NoError(t, err)
	first, second := sqlitetest.Open(t), sqlitetest.Open(t)

	sqlitetest.AddPerson(t, first, "first")

	var applied, people int
	require.NoError(t, second.QueryRowContext(t.Context(), "SELECT count(*) FROM schema_migrations").Scan(&applied))
	require.NoError(t, second.QueryRowContext(t.Context(), "SELECT count(*) FROM people").Scan(&people))
	assert.Equal(t, len(names), applied)
	assert.Zero(t, people, "the databases share nothing")
}

func TestAddPersonGivesEachPersonAnIDOfTheirOwn(t *testing.T) {
	db := sqlitetest.Open(t)

	first, second := sqlitetest.AddPerson(t, db, "first"), sqlitetest.AddPerson(t, db, "second")

	assert.Positive(t, first)
	assert.Greater(t, second, first)
	var name string
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT name FROM people WHERE id = ?", second).Scan(&name))
	assert.Equal(t, "second", name)
}
