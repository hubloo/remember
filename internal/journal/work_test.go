package journal_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/jobs/jobstest"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/journal/mocks"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func (h *harness) work(t *testing.T) jobs.Work {
	t.Helper()
	return journal.NewWork(h.store, h.traces, h.writer(t))
}

func TestWorkPassesTheContractOfAWork(t *testing.T) {
	jobstest.RunWork(t, func(t *testing.T) jobstest.Subject {
		h := newHarness(t)
		h.model.answer = `{"trivial": true}`
		turn := 0
		return jobstest.Subject{
			Work: h.work(t),
			Queue: func(t *testing.T) string {
				turn++
				return records.Job{Person: h.owner, ID: h.add(t, h.owner, 7, turnTrace(session, turn))}.Key()
			},
			Ledger: h.ledger,
		}
	})
}

func TestWorkWritesTheEntryOfTheTraceItsKeyNames(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	id := h.add(t, h.other, 9, turnTrace(session, 1))
	w := h.work(t)

	keys, err := w.Due(t.Context(), 10)
	require.NoError(t, err)
	require.Equal(t, []string{records.Job{Person: h.other, ID: id}.Key()}, keys)
	require.NoError(t, w.Run(t.Context(), keys[0]))

	assert.Len(t, h.written(t, h.other, session), 1)
	assert.Empty(t, h.written(t, h.owner, session))
}

func TestWorkRunsAKeyOfNoTraceAsDone(t *testing.T) {
	h := newHarness(t)
	id := h.add(t, h.owner, 7, turnTrace(session, 1))

	require.NoError(t, h.work(t).Run(t.Context(), records.Job{Person: h.other, ID: id}.Key()))

	assert.Empty(t, h.model.asked())
	_, pending := h.pending(t, h.owner, id)
	assert.True(t, pending)
}

func TestWorkRefusesAKeyOfNoJob(t *testing.T) {
	h := newHarness(t)

	require.ErrorIs(t, h.work(t).Run(t.Context(), "88123"), records.ErrInvalidJob)
}

func TestWorkTellsAnOutageOfTheModelFromAFailure(t *testing.T) {
	for failure, later := range map[error]bool{
		model.ErrUnavailable: true,
		model.ErrFailed:      false,
		model.ErrTimeout:     false,
		model.ErrRefused:     false,
	} {
		h := newHarness(t)
		h.model.err = failure
		key := records.Job{Person: h.owner, ID: h.add(t, h.owner, 7, turnTrace(session, 1))}.Key()

		err := h.work(t).Run(t.Context(), key)

		require.ErrorIs(t, err, failure)
		assert.Equal(t, later, errors.Is(err, jobs.ErrLater), "%v", failure)
		assert.NotErrorIs(t, err, jobs.ErrHeld, "%v", failure)
	}
}

func TestWorkHoldsTheTracesOfAPersonWhoseCredentialsDoNotWork(t *testing.T) {
	h := newHarness(t)
	h.model.err = fmt.Errorf("%w: %w", model.ErrCredentialsRefused, model.ErrCredentialsUnavailable)
	id := h.add(t, h.owner, 7, turnTrace(session, 1))

	err := h.work(t).Run(t.Context(), records.Job{Person: h.owner, ID: id}.Key())

	require.ErrorIs(t, err, jobs.ErrHeld)
	person, _ := jobs.HeldPerson(err)
	assert.Equal(t, h.owner, person, "a release of the person runs it again")
	require.ErrorIs(t, err, model.ErrCredentialsRefused)
	require.NotErrorIs(t, err, jobs.ErrLater, "the traces of the others go on")
	_, pending := h.pending(t, h.owner, id)
	assert.True(t, pending, "the trace waits")
}

func TestWorkFailsWhenItCannotFindWhatIsDue(t *testing.T) {
	traces := mocks.NewTraces(t)
	traces.EXPECT().Due(mock.Anything, 10).Return(nil, errFailure)
	h := newHarness(t)
	w := journal.NewWork(h.store, func(store.Tx) journal.Traces { return traces }, h.writer(t))

	_, err := w.Due(t.Context(), 10)

	require.ErrorIs(t, err, errFailure)
}
