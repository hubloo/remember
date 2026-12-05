package hook_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

)

// farServer makes the server of m answer after the budgets of the hooks the agent waits for, and
// well within that of a hook it does not wait for.
func farServer(m *machine) {
	m.parts.Budgets.Recall = 50 * time.Millisecond
	m.parts.Budgets.End = 50 * time.Millisecond
	m.parts.Budgets.Async = 10 * time.Second
	m.server.slow(200*time.Millisecond, 0)
}

// lastHook returns the line the last hook logged as it ended.
func lastHook(m *machine) map[string]any {
	m.t.Helper()
	var last map[string]any
	for _, line := range m.logLines() {
		if line["message"] == "hook" {
			last = line
		}
	}
	require.NotNil(m.t, last)
	return last
}

func TestAMessageTheAgentWaitsForGivesUpTheRecallOfAFarServer(t *testing.T) {
	m := newMachine(t)
	farServer(m)

	m.message("Why does the planner skip the beds?")

	assert.NotContains(t, lastHook(m), "recall", "the hook gives up within the budget of a recall")
}

func TestAMessageTheAgentDoesNotWaitForStartsItsRecallOnAFarServer(t *testing.T) {
	m := newMachine(t)
	farServer(m)
	m.parts.Async = true

	m.message("Why does the planner skip the beds?")

	assert.Equal(t, true, lastHook(m)["recall"])
	require.Len(t, m.server.started, 1)
	assert.Equal(t, "Why does the planner skip the beds?", m.server.started[0].GetMessage())
}

func TestAnEndTheAgentWaitsForLeavesItQueuedOnAFarServer(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	farServer(m)

	m.end("prompt_input_exit")

	assert.InDelta(t, 0, lastHook(m)["ended"], 0, "the hook gives up within the budget of an end")
	assert.Equal(t, 1, m.pending(session), "the end waits in the queue for the next hook")
}

func TestAnEndTheAgentDoesNotWaitForReachesAFarServer(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	farServer(m)
	m.parts.Async = true

	m.end("prompt_input_exit")

	require.Len(t, m.server.ended, 1)
	assert.Equal(t, uint32(1), m.server.ended[0].GetTurnCount())
	assert.Zero(t, m.pending(session))
}
