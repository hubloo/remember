package hook_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// interrupt writes in the transcript the notice Claude Code writes when the user interrupts the
// agent, which runs no hook at the end of the turn.
func (m *machine) interrupt() {
	m.t.Helper()
	m.turns++
	m.appendLine(map[string]any{"type": "user", "uuid": "i-1", "message": map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "text", "text": "[Request interrupted by user]"}},
	}})
}

func TestATurnTheUserInterruptedThenLeftIsQueuedBeforeTheEnd(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "grep -rn crop planner/"}, "planner/beds.go:12: if bed.Crop == nil")
	m.interrupt()

	m.end("prompt_input_exit")

	assert.Equal(t, []string{session + "/1"}, m.server.sent())
	trace := m.lastTrace()
	assert.Equal(t, "Why does the planner skip the beds?", trace.GetUserMessage())
	require.Len(t, trace.GetActions(), 1)
	require.Len(t, m.server.ended, 1)
	assert.Equal(t, uint32(1), m.server.ended[0].GetTurnCount())
	assert.Zero(t, m.pending(session))
}

func TestATurnTheUserInterruptedIsQueuedAtTheNextMessage(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "grep -rn crop planner/"}, "planner/beds.go:12: if bed.Crop == nil")
	m.interrupt()

	m.message("Look at the tests instead.")
	m.answer("They pass.")

	assert.Equal(t, []string{session + "/1", session + "/2"}, m.server.sent(), "the turns in their order")
	var messages []string
	for _, req := range m.server.submitted {
		for _, turn := range req.GetTurns() {
			messages = append(messages, turn.GetUserMessage())
		}
	}
	assert.Equal(t, []string{"Why does the planner skip the beds?", "Look at the tests instead."}, messages)
	require.Len(t, m.server.started, 2, "the recall of the next message starts all the same")
	assert.Equal(t, uint32(2), m.server.started[1].GetTurnIndex())
}

func TestATurnQueuedAtItsEndIsNotQueuedAgain(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")

	m.message("fix it")
	m.answer("Fixed.")
	m.end("prompt_input_exit")

	assert.Equal(t, []string{session + "/1", session + "/2"}, m.server.sent())
	require.Len(t, m.server.ended, 1)
	assert.Equal(t, uint32(2), m.server.ended[0].GetTurnCount())
}

func TestTheEndOfASessionWhoseLastTurnWasQueuedReadsNoTranscript(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.transcript = filepath.Join(m.home.Dir, "unreadable")
	require.NoError(t, os.Mkdir(m.transcript, 0o700))

	m.end("prompt_input_exit")

	require.Len(t, m.server.ended, 1)
	assert.Equal(t, uint32(1), m.server.ended[0].GetTurnCount(), "the state tells the count")
	for _, line := range m.logLines() {
		assert.NotEqual(t, "read the turn", line["message"])
	}
}
