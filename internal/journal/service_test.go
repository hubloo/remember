package journal_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/records"
)

var session = records.SessionKey{Agent: journal.ClaudeCode, ID: "0f6c1d4e-session"}

func TestStoreKeepsATraceAndRecordsItsTurnInItsSession(t *testing.T) {
	h := newHarness(t)
	received := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	j := journal.WithClock(h.journal(), func() time.Time { return received })
	tr := turnTrace(session, 1)

	require.NoError(t, j.Store(t.Context(), h.owner, 7, tr))

	assert.Equal(t, []journal.Turn{{Session: session, Index: 1, Machine: 7, Project: golang, ReceivedAt: received}},
		h.sessions.turns)
	due := h.due(t)
	require.Len(t, due, 1)
	p, ok := h.pending(t, h.owner, due[0].ID)
	require.True(t, ok)
	assert.Equal(t, journal.Pending{ID: due[0].ID, Machine: 7, Trace: tr}, p)
	assert.Equal(t, []string{journal.WorkName}, h.waker.names(), "the writer is woken")
}

func TestStoreKeepsNothingOfATurnItsSessionReceivedAlready(t *testing.T) {
	h := newHarness(t)
	j := h.journal()
	require.NoError(t, j.Store(t.Context(), h.owner, 7, turnTrace(session, 2)))
	due := h.due(t)
	require.Len(t, due, 1)
	h.deleteTrace(t, h.owner, due[0].ID)

	for _, index := range []int{2, 1} {
		require.NoError(t, j.Store(t.Context(), h.owner, 7, turnTrace(session, index)), "turn %d", index)
	}

	assert.Empty(t, h.due(t), "a turn journaled or below it is not kept again")
	assert.Len(t, h.waker.names(), 1, "nothing new wakes the writer")
}

func TestStoreRefusesATraceThatIsNotValidAndKeepsNothing(t *testing.T) {
	h := newHarness(t)
	invalid := turnTrace(session, 0)
	unknown := turnTrace(records.SessionKey{Agent: "codex", ID: session.ID}, 1)

	require.ErrorIs(t, h.journal().Store(t.Context(), h.owner, 7, invalid), journal.ErrInvalidTrace)
	require.ErrorIs(t, h.journal().Store(t.Context(), h.owner, 7, unknown), journal.ErrUnknownAgent)

	assert.Empty(t, h.sessions.turns)
	assert.Empty(t, h.due(t))
}

func TestStoreKeepsNothingWhenItsSessionCannotTakeTheTurn(t *testing.T) {
	h := newHarness(t)
	h.sessions.err = errFailure

	err := h.journal().Store(t.Context(), h.owner, 7, turnTrace(session, 1))

	require.ErrorIs(t, err, errFailure)
	assert.Empty(t, h.due(t))
	assert.Empty(t, h.waker.names())
}

func TestStoreKeepsTheTracesOfEachPersonApart(t *testing.T) {
	h := newHarness(t)
	j := h.journal()

	require.NoError(t, j.Store(t.Context(), h.owner, 7, turnTrace(session, 1)))
	require.NoError(t, j.Store(t.Context(), h.other, 9, turnTrace(session, 1)))

	due := h.due(t)
	require.Len(t, due, 2)
	assert.Equal(t, []int64{h.owner, h.other}, []int64{due[0].Person, due[1].Person})
}
