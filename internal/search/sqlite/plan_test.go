package sqlite

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
)

// plan returns how SQLite runs query, step by step.
func plan(t *testing.T, query string, args ...any) string {
	t.Helper()
	rows, err := sqlitetest.Open(t).QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var steps []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		steps = append(steps, detail)
	}
	require.NoError(t, rows.Err())
	return strings.Join(steps, "\n")
}

func TestAMatchRunsTheFullTextOnceAndReadsTheDocumentOfEachMatch(t *testing.T) {
	place := records.Place{Level: records.LevelProject, Key: "github.com/golang/go"}
	for _, f := range []search.Filter{search.Within(project.Project{Key: "github.com/golang/go"}), {All: true}, {Place: &place}} {
		condition, args := where(f)

		steps := plan(t, matchSQL(condition), append(append([]any{`"wal"`, 1}, args...), 10)...)

		assert.True(t, strings.HasPrefix(steps, "SCAN documents_fts VIRTUAL TABLE INDEX 0:M"), steps)
		assert.Contains(t, steps, "SEARCH d USING INTEGER PRIMARY KEY (rowid=?)")
	}
}

func TestTheDocumentsAreReadByTheirIDs(t *testing.T) {
	steps := plan(t, documentsSQL, "[1,2]", 1)

	assert.Contains(t, steps, "SEARCH d USING INTEGER PRIMARY KEY (rowid=?)")
}

func TestTheVectorsAreReadByTheirDocuments(t *testing.T) {
	steps := plan(t, getSQL, "[1,2]", "bge-m3", 1)

	assert.Contains(t, steps, "SEARCH v USING INDEX sqlite_autoindex_vectors_1 (document_id=? AND model=?)")
}

func TestTheVectorsOfAPersonAreLoadedThroughTheirIndex(t *testing.T) {
	steps := plan(t, loadSQL, 1, "bge-m3", 1)

	assert.Contains(t, steps, "SEARCH v USING INDEX vectors_by_person (person_id=? AND model=?)")
	assert.Contains(t, steps, "SEARCH d USING INTEGER PRIMARY KEY (rowid=?)")
}

func TestThePeopleSetAsideAreReadOnce(t *testing.T) {
	steps := plan(t, waitingSQL, "bge-m3", search.EmbedWorkName, 10)

	assert.Contains(t, steps, "LIST SUBQUERY 2\nSEARCH a USING INDEX sqlite_autoindex_job_attempts_1 (work=?)", steps)
}

func TestThePeopleSetAsideFromThePurgesAreReadOnce(t *testing.T) {
	steps := plan(t, purgingSQL, search.PurgeWorkName, 10)

	assert.Contains(t, steps, "LIST SUBQUERY 1\nSEARCH a USING INDEX sqlite_autoindex_job_attempts_1 (work=?)", steps)
	assert.NotContains(t, steps, "TEMP B-TREE", "the asks are read in their order")
}
