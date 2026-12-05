package hook_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/capture"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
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

// prompt returns the event of a message of the user, with its id.
func (m *machine) prompt(text, id string) map[string]any {
	return m.event("UserPromptSubmit", map[string]any{"prompt": text, "prompt_id": id})
}

// written writes a message of the user in the transcript, with its id.
func (m *machine) written(text, id string) {
	m.t.Helper()
	m.appendLine(map[string]any{"type": "user", "uuid": fmt.Sprintf("u-%d", m.turns+1), "promptId": id, "timestamp": now.Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": text}})
}

// local runs the hook of a message the agent waits for, as setup installs it, then writes the
// message in the transcript, and returns its event for the hook the agent does not wait for.
func (m *machine) local(text, id string) map[string]any {
	m.t.Helper()
	input := m.prompt(text, id)
	m.keepTurn(input)
	m.written(text, id)
	return input
}

// keepTurn runs the hook of a message the agent waits for, as setup installs it, with the event
// input.
func (m *machine) keepTurn(input map[string]any) {
	m.t.Helper()
	parts := m.parts
	parts.Local = true
	require.Empty(m.t, <-m.aside(parts, agent.MomentUserMessage, input), "a message of the user is answered nothing")
}

// previousBlock is readyBlock, the recall of the turn before.
var previousBlock = strings.Replace(readyBlock, "this message", "the previous message", 1)

// heldQueue is a queue whose appends wait for the test to open its gate.
type heldQueue struct {
	capture.Queue
	gate *gate
}

func (q heldQueue) Append(ctx context.Context, session string, record []byte) error {
	q.gate.arrived <- struct{}{}
	<-q.gate.open
	return q.Queue.Append(ctx, session, record)
}

func TestTheHookOfAMessageTheAgentWaitsForKeepsTheTurnWithoutTheServer(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "grep -rn crop planner/"}, "planner/beds.go:12: if bed.Crop == nil")
	m.interrupt()

	m.local("Look at the tests instead.", "p-2")

	require.Len(t, m.server.started, 1, "the recall of the first message alone")
	assert.Empty(t, m.server.sent(), "the turn the user interrupted is queued, not sent")
	assert.Equal(t, 1, m.pending(session))
	assert.InDelta(t, 2, lastHook(m)["turn"], 0)
}

func TestATurnTheUserInterruptedReachesTheServerBeforeTheNextWhoseRecallStartsLate(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "grep -rn crop planner/"}, "planner/beds.go:12: if bed.Crop == nil")
	m.interrupt()

	input := m.local("Look at the tests instead.", "p-2")
	m.answer("They pass.")
	assert.Empty(t, <-m.recall(input), "the hook the agent does not wait for, once the turn ended")
	m.end("prompt_input_exit")

	assert.Equal(t, []string{session + "/1", session + "/2"}, m.server.sent(), "the turns in their order")
	require.Len(t, m.server.ended, 1)
	assert.Equal(t, uint32(2), m.server.ended[0].GetTurnCount())
	require.Len(t, m.server.started, 2)
	assert.Equal(t, uint32(2), m.server.started[1].GetTurnIndex(), "the late hook tells its turn by the id of its message")
}

func TestTheActionsOfATurnWhoseRecallStillStartsTellItFromTheTurnBefore(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING})
	assert.Empty(t, m.action())
	m.answer("Because they have no crop.")
	m.server.answerRecall(1, ready)
	gate := m.server.gateRoute("start")

	written := m.recall(m.local("fix it", "p-2"))
	gate.waitArrived(t)

	assert.Equal(t, previousBlock, m.action(), "the recall of the turn before, while the server still starts this one's")
	m.server.answerRecall(2, ready)
	close(gate.open)
	assert.Empty(t, <-written)
	assert.Equal(t, readyBlock, m.action(), "the recall of this turn, once started")
	assert.Equal(t, []uint32{1, 1, 2, 2}, sorted(m.server.asked()), "the recall of this turn by the hook of its message, then by the action of a near server")
}

func TestARecallThatStartsBeforeItsTurnIsKeptIsDelivered(t *testing.T) {
	m := newMachine(t)
	m.start()
	input := m.prompt("Why does the planner skip the beds?", "p-1")
	m.server.answerRecall(1, ready)

	assert.Empty(t, <-m.recall(input), "the hook the agent does not wait for, first")
	m.keepTurn(input)
	m.written("Why does the planner skip the beds?", "p-1")

	assert.Equal(t, readyBlock, m.action())
}

func TestTheTurnIsKeptBeforeTheTurnTheUserInterruptedIsQueued(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "grep -rn crop planner/"}, "planner/beds.go:12: if bed.Crop == nil")
	m.interrupt()
	m.server.answerRecall(1, ready)
	held := &gate{arrived: make(chan struct{}, 16), open: make(chan struct{})}
	parts := m.parts
	parts.Local, parts.Queue = true, heldQueue{Queue: m.queue, gate: held}

	written := m.aside(parts, agent.MomentUserMessage, m.prompt("Look at the tests instead.", "p-2"))
	held.waitArrived(t)

	assert.Equal(t, previousBlock, m.action(), "the recall of the turn interrupted, while the hook queues it")
	close(held.open)
	assert.Empty(t, <-written)
	assert.Equal(t, 1, m.pending(session))
}

func TestTheHookOfAMessageThatRunsLateLeavesTheTurnOfTheNext(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.written("fix it", "p-2")
	m.answer("Fixed.")
	m.message("Now the tests.")

	assert.Empty(t, m.run(agent.MomentUserMessage, m.prompt("fix it", "p-2")), "the hook of the message before, late")
	assert.InDelta(t, 2, lastHook(m)["turn"], 0, "the late hook reads its own turn")

	m.server.answerRecall(2, ready)
	m.server.answerRecall(3, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING})
	assert.Equal(t, previousBlock, m.action(), "the recall of the late message, as that of the message before")
	m.server.answerRecall(3, ready)
	assert.Equal(t, readyBlock, m.action(), "the recall of the turn at work, as this message's")
}

func TestAMessageTheUserSendsWhileTheAgentWorksDeliversNoRecallTwice(t *testing.T) {
	m := newMachine(t)
	m.server.answerRecall(1, ready)
	assert.Empty(t, <-m.recall(m.local("Why does the planner skip the beds?", "p-1")))
	assert.Equal(t, readyBlock, m.action())

	// Claude Code gives the message to the agent within the turn at work, and writes it as no
	// message of its own.
	more := m.prompt("Look at the tests too.", "p-1")
	m.keepTurn(more)
	assert.Empty(t, <-m.recall(more))

	require.Len(t, m.server.started, 2, "the message starts the recall of the turn again")
	assert.Empty(t, m.action(), "the recall of the turn, delivered already")
}

func TestARecallThatStartsOnceTheSessionEndedLeavesNoState(t *testing.T) {
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	input := m.local("fix it", "p-2")
	m.answer("Fixed.")
	m.end("prompt_input_exit")

	assert.Empty(t, <-m.recall(input))

	require.Len(t, m.server.started, 2, "the server starts the recall all the same")
	_, err := os.Stat(filepath.Join(m.home.ClientDir(), "sessions", session+".json"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "the state of the session stays forgotten")
}
