package sqlite_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/searchtest"
)

func TestVectorsContract(t *testing.T) {
	searchtest.RunVectors(t, open)
}

func TestRemovingAPersonRemovesTheirVectors(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, "The scheduler.")
	require.NoError(t, f.Vectors.Put(t.Context(), f.Owner, "bge-m3", []search.Vector{{ID: id, Text: "The scheduler.", Values: []float32{1}}}))

	_, err := f.db.ExecContext(t.Context(), "DELETE FROM people WHERE id = ?", f.Owner)
	require.NoError(t, err)

	var rows int
	require.NoError(t, f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM vectors").Scan(&rows))
	assert.Zero(t, rows)
}

func TestTheVectorsFailOnAValueTheyCannotRead(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, "The scheduler.")
	_, err := f.db.ExecContext(t.Context(),
		"INSERT INTO vectors (document_id, person_id, model, vector) VALUES (?, ?, 'bge-m3', x'000000')", id, f.Owner)
	require.NoError(t, err)

	_, loadErr := f.Vectors.Load(t.Context(), f.Owner, "bge-m3")
	_, getErr := f.Vectors.Get(t.Context(), f.Owner, "bge-m3", []int64{id})

	require.ErrorContains(t, loadErr, "holds no whole float32")
	require.ErrorContains(t, getErr, "holds no whole float32")
}

func TestTheVectorsFailOnAClosedDatabase(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.db.Close())

	_, waitingErr := f.Vectors.Waiting(t.Context(), "bge-m3", 1)
	_, unembeddedErr := f.Vectors.Unembedded(t.Context(), f.Owner, "bge-m3", 1)
	putErr := f.Vectors.Put(t.Context(), f.Owner, "bge-m3", nil)
	_, loadErr := f.Vectors.Load(t.Context(), f.Owner, "bge-m3")
	_, getErr := f.Vectors.Get(t.Context(), f.Owner, "bge-m3", []int64{1})

	require.ErrorContains(t, waitingErr, "find the people waiting for vectors")
	require.ErrorContains(t, unembeddedErr, "find the documents without a vector")
	require.ErrorContains(t, putErr, "keep vectors")
	require.ErrorContains(t, loadErr, "load the vectors")
	require.ErrorContains(t, getErr, "read vectors")
}

func TestTheVectorsFailOnRowsTheyCannotRead(t *testing.T) {
	f := newFixture(t)
	f.loosen(t)

	_, waitingErr := f.Vectors.Waiting(t.Context(), "e5", 10)
	_, unembeddedErr := f.Vectors.Unembedded(t.Context(), f.Owner, "e5", 10)
	_, loadErr := f.Vectors.Load(t.Context(), f.Owner, "bge-m3")

	require.ErrorContains(t, waitingErr, "find the people waiting for vectors")
	require.ErrorContains(t, unembeddedErr, "find the documents without a vector")
	require.ErrorContains(t, loadErr, "load the vectors")
}

func TestTheVectorsFailOnATableTheyCannotWrite(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, "The scheduler.")
	_, err := f.db.ExecContext(t.Context(), "DROP TABLE vectors")
	require.NoError(t, err)

	err = f.Vectors.Put(t.Context(), f.Owner, "bge-m3", []search.Vector{{ID: id, Text: "The scheduler.", Values: []float32{1}}})

	require.ErrorContains(t, err, "keep vectors")
}
