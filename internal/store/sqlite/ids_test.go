package sqlite

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/store"
)

func TestTheIdentifiersNameTheirKindForTheirPersonAlone(t *testing.T) {
	db := sqlitetest.Open(t)
	owner, other := sqlitetest.AddPerson(t, db, "owner"), sqlitetest.AddPerson(t, db, "other")
	ids := &identifiers{conn: db}

	entry, err := ids.Next(t.Context(), owner, store.KindJournalEntry)
	require.NoError(t, err)
	fact, err := ids.Next(t.Context(), owner, store.KindFact)
	require.NoError(t, err)

	assert.Greater(t, fact, entry)
	kind, err := ids.Kind(t.Context(), owner, fact)
	require.NoError(t, err)
	assert.Equal(t, store.KindFact, kind)
	_, err = ids.Kind(t.Context(), other, fact)
	require.ErrorIs(t, err, store.ErrIDNotFound)
}

func TestDeletingAPersonDeletesTheirIdentifiersAndNoneIsGivenAgain(t *testing.T) {
	db := sqlitetest.Open(t)
	gone, kept := sqlitetest.AddPerson(t, db, "gone"), sqlitetest.AddPerson(t, db, "kept")
	ids := &identifiers{conn: db}
	first, err := ids.Next(t.Context(), kept, store.KindThread)
	require.NoError(t, err)
	last, err := ids.Next(t.Context(), gone, store.KindThread)
	require.NoError(t, err)

	_, err = db.ExecContext(t.Context(), "DELETE FROM people WHERE id = ?", gone)
	require.NoError(t, err)

	_, err = ids.Kind(t.Context(), gone, last)
	require.ErrorIs(t, err, store.ErrIDNotFound)
	var left int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM identifiers WHERE person_id = ?", gone).Scan(&left))
	assert.Zero(t, left)
	kind, err := ids.Kind(t.Context(), kept, first)
	require.NoError(t, err)
	assert.Equal(t, store.KindThread, kind, "the identifiers of the others stay")
	next, err := ids.Next(t.Context(), kept, store.KindThread)
	require.NoError(t, err)
	assert.Greater(t, next, last, "the greatest identifier is not given again once its row is gone")
}

func TestTheIdentifiersRefuseAPersonTheyDoNotKnow(t *testing.T) {
	db := sqlitetest.Open(t)
	stranger := sqlitetest.AddPerson(t, db, "known") + 1

	_, err := (&identifiers{conn: db}).Next(t.Context(), stranger, store.KindFact)

	require.ErrorContains(t, err, "give an identifier")
}

func TestTheIdentifiersRefuseAKindTheAgentDoesNotSee(t *testing.T) {
	db := sqlitetest.Open(t)
	owner := sqlitetest.AddPerson(t, db, "owner")

	_, err := (&identifiers{conn: db}).Next(t.Context(), owner, "person")

	require.ErrorIs(t, err, store.ErrUnknownKind)
}

func TestTheIdentifiersFailOnAClosedDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	owner := sqlitetest.AddPerson(t, db, "owner")
	ids := &identifiers{conn: db}
	require.NoError(t, db.Close())

	_, err := ids.Next(t.Context(), owner, store.KindFact)
	require.ErrorContains(t, err, "give an identifier")
	_, err = ids.Kind(t.Context(), owner, 1)
	require.ErrorContains(t, err, "find the kind of an identifier")
}
