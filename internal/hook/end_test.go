package hook_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestSessionEndEndsTheSessionWithItsTurns(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.message("fix it")
	m.answer("Fixed.")

	m.end("prompt_input_exit")

	require.Len(t, m.server.ended, 1)
	assert.True(t, proto.Equal(&rememberv1.EndSessionRequest{
		SessionId: session,
		Agent:     "claude-code",
		Project:   &rememberv1.ProjectRef{Key: garden.Key, Organization: garden.Organization, Name: garden.Name},
		Reason:    rememberv1.SessionEndReason_SESSION_END_REASON_EXITED,
		TurnCount: 2,
	}, m.server.ended[0]))
	assert.Zero(t, m.pending(session))
	states, err := filepath.Glob(filepath.Join(m.home.ClientDir(), "sessions", "*.json"))
	require.NoError(t, err)
	assert.Empty(t, states, "the state of a session ended is forgotten")
}

func TestSessionEndCountsTheTurnsOfTheTranscriptWithoutState(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	require.NoError(t, os.RemoveAll(filepath.Join(m.home.ClientDir(), "sessions")))

	m.end("clear")

	require.Len(t, m.server.ended, 1)
	assert.Equal(t, uint32(1), m.server.ended[0].GetTurnCount())
	assert.Equal(t, rememberv1.SessionEndReason_SESSION_END_REASON_CLEARED, m.server.ended[0].GetReason())
}

func TestSessionEndOfASessionWithoutTurnsTellsNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.start()

	m.end("other")

	assert.Empty(t, m.server.ended)
	assert.Zero(t, m.pending(session))
	states, err := filepath.Glob(filepath.Join(m.home.ClientDir(), "sessions", "*.json"))
	require.NoError(t, err)
	assert.Empty(t, states, "the state of a session ended is forgotten")
}

func TestTheEndOfASessionReachesTheServerAfterItsTurns(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.down()
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.end("prompt_input_exit")
	assert.Equal(t, 2, m.pending(session), "the turn, then the end")
	m.up()
	next := m.other()

	next.start()

	assert.Equal(t, []string{session + "/1"}, m.server.sent())
	require.Len(t, m.server.ended, 1)
	assert.Equal(t, session, m.server.ended[0].GetSessionId())
	assert.Zero(t, m.pending(session))
}

func TestTheEndOfASessionWaitsForTheTurnsBeforeIt(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerTurns(func(*rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int) {
		return nil, http.StatusInternalServerError
	})
	m.answer("Because they have no crop.")

	m.end("prompt_input_exit")

	assert.Empty(t, m.server.ended)
	assert.Equal(t, 2, m.pending(session))
}

func TestAnEndTheServerRefusesLeavesTheQueue(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.server.failRoute("end", http.StatusBadRequest)

	m.end("prompt_input_exit")

	assert.Zero(t, m.pending(session))
}

func TestAnEndTheServerFailsStaysInTheQueue(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.server.failRoute("end", http.StatusInternalServerError)

	m.end("prompt_input_exit")

	assert.Equal(t, 1, m.pending(session))
}

func TestSessionEndCountsTheTurnsOfItsStateWithoutATranscriptThatReads(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.lines.Reset()
	require.NoError(t, os.Mkdir(m.transcript, 0o700))

	m.end("prompt_input_exit")

	require.Len(t, m.server.ended, 1)
	assert.Equal(t, uint32(1), m.server.ended[0].GetTurnCount())
}

func TestSessionEndWithoutAQueueTellsNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	require.NoError(t, os.MkdirAll(m.home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(m.home.Queue(), []byte("a file"), 0o600))

	m.end("prompt_input_exit")

	assert.Empty(t, m.server.ended)
	assert.Contains(t, m.lastLine()["error"], "queue the end")
}
