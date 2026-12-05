package records_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func TestRestoreWritesRecordsOfEveryKindWithTheirDates(t *testing.T) {
	m := newMemory()
	rs := []records.Restored{
		entry("Moved the socket under the data folder."),
		summary("Moved the socket and wrote its doctor check."),
		thread("The doctor does not check the socket yet. It should."),
		fact("The socket of the server is readable by its account only."),
	}

	ids, err := records.NewRecords(m, allKeepers(t)).Restore(t.Context(), owner, rs)

	require.NoError(t, err)
	assert.Equal(t, []string{"write"}, m.units, "one unit of work")
	found, err := records.NewRecords(m, allKeepers(t)).Get(t.Context(), owner, ids)
	require.NoError(t, err)
	require.Len(t, found.Records, len(rs))
	for i, r := range found.Records {
		assert.Equal(t, ids[i], r.ID)
		assert.Equal(t, rs[i].Kind, r.Kind)
		assert.Equal(t, rs[i].Text, r.Text)
		assert.True(t, rs[i].CreatedAt.Equal(r.CreatedAt), "its original date")
	}
}

func TestRestoreRunTwiceAddsNothing(t *testing.T) {
	m := newMemory()
	rs := []records.Restored{fact("The ids of the records share one sequence."), entry("Added the sequence of ids.")}
	first := restored(t, m, owner, rs...)

	again := restored(t, m, owner, rs...)

	assert.Equal(t, first, again, "the ids of the records held already")
	assert.Equal(t, len(rs), m.records())
}

func TestRestoreBringsBackWhatWasForgottenSince(t *testing.T) {
	m := newMemory()
	rs := []records.Restored{fact("The recap fits in 8 KB."), fact("The recall picks three records at most.")}
	first := restored(t, m, owner, rs...)
	m.forget(first[1])

	again := restored(t, m, owner, rs...)

	assert.Equal(t, first[0], again[0])
	assert.Greater(t, again[1], first[1], "a new id")
}

func TestRestoreWritesForEachPersonApart(t *testing.T) {
	m := newMemory()
	r := fact("Commits are small, each with its why.")
	mine := restored(t, m, owner, r)

	theirs := restored(t, m, other, r)

	assert.NotEqual(t, mine, theirs)
	assert.Equal(t, 2, m.records())
}

func TestRestoreRefusesARecordNotValidAndWritesNothing(t *testing.T) {
	m := newMemory()
	undated := entry("Rotated the key of the staging server.")
	undated.CreatedAt = time.Time{}

	_, err := records.NewRecords(m, allKeepers(t)).Restore(t.Context(), owner, []records.Restored{fact("Kept."), undated})

	require.ErrorIs(t, err, records.ErrInvalidRestore)
	assert.Contains(t, err.Error(), "records[1]", "which record")
	assert.NotContains(t, err.Error(), "staging", "never its text")
	assert.Empty(t, m.units, "validated before any unit of work")
	assert.Zero(t, m.records())
}

func TestRestoreLandsWholeOrNotAtAll(t *testing.T) {
	m := newMemory()

	_, err := records.NewRecords(m, allKeepers(t)).Restore(t.Context(), owner,
		[]records.Restored{fact("Kept, then undone."), entry("Kept, then undone too."), fact(failing)})

	require.ErrorIs(t, err, errFailure)
	assert.Contains(t, err.Error(), "records[2]")
	assert.Zero(t, m.records(), "nothing written")
}

func TestRestoreFailsForAKindNoDomainKeepsAndWritesNothing(t *testing.T) {
	m := newMemory()
	keepers, err := records.NewKeepers([]records.KindKeeper{kindKeeper(store.KindFact)})
	require.NoError(t, err)

	_, err = records.NewRecords(m, keepers).Restore(t.Context(), owner,
		[]records.Restored{fact("Kept, then undone."), entry("No domain keeps the entries.")})

	require.ErrorIs(t, err, store.ErrUnknownKind)
	assert.Contains(t, err.Error(), "records[1]")
	assert.Zero(t, m.records())
}

func TestRestoreFailsWithItsUnitOfWork(t *testing.T) {
	m := newMemory()
	m.begin = errFailure

	_, err := records.NewRecords(m, allKeepers(t)).Restore(t.Context(), owner, []records.Restored{fact("Never written.")})

	require.ErrorIs(t, err, errFailure)
}

func TestRestoreWritesUpToItsLimit(t *testing.T) {
	m := newMemory()
	rs := make([]records.Restored, records.RestoreLimit+1)
	for i := range rs {
		rs[i] = fact(fmt.Sprintf("Fact number %d.", i))
	}
	restore := records.NewRecords(m, allKeepers(t)).Restore

	_, err := restore(t.Context(), owner, rs)

	require.ErrorIs(t, err, records.ErrTooMany)
	assert.Empty(t, m.units)

	ids, err := restore(t.Context(), owner, rs[:records.RestoreLimit])

	require.NoError(t, err)
	assert.Len(t, ids, records.RestoreLimit)
	assert.Equal(t, records.RestoreLimit, m.records())
}

func TestRestoreOfNoRecordWritesNothing(t *testing.T) {
	m := newMemory()

	ids, err := records.NewRecords(m, allKeepers(t)).Restore(t.Context(), owner, nil)

	require.NoError(t, err)
	assert.Empty(t, ids)
	assert.Empty(t, m.units)
}

func TestRestoreLeavesOutAReplacedByTheCallerGives(t *testing.T) {
	m := newMemory()
	r := fact("The person reviews every pull request.")
	r.ReplacedBy = 77

	ids := restored(t, m, owner, r)

	found, err := records.NewRecords(m, allKeepers(t)).Get(t.Context(), owner, ids)
	require.NoError(t, err)
	require.Len(t, found.Records, 1)
	assert.Zero(t, found.Records[0].ReplacedBy)
}
