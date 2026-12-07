package hook_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/hook"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/config"
)

// pending is the answer of a recall the server is still at work on.
var pending = &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING}

// lastHookOf returns the line the last hook of moment logged as it ended.
func lastHookOf(m *machine, moment string) map[string]any {
	m.t.Helper()
	var last map[string]any
	for _, line := range m.logLines() {
		if line["message"] == "hook" && line["moment"] == moment {
			last = line
		}
	}
	require.NotNil(m.t, last, "no hook of %s", moment)
	return last
}

// waitAsked waits for the server to be asked for the recall of a turn n times.
func (m *machine) waitAsked(n int) {
	m.t.Helper()
	require.Eventually(m.t, func() bool { return len(m.server.asked()) >= n }, 10*time.Second, time.Millisecond)
}

// statePath is the file of the state of the session of the tests.
func (m *machine) statePath() string {
	return filepath.Join(m.home.ClientDir(), "sessions", session+".json")
}

func TestAFarServerDeliversTheRecallAtTheFirstActionOnceReadyWithNoCallOfTheActions(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Budgets.Recall = 100 * time.Millisecond
	m.server.slow(300*time.Millisecond, 0)
	m.server.answerRecall(1, pending)

	written := m.recall(m.local("Why does the planner skip the beds?", "p-1"))
	m.waitAsked(1)
	assert.Empty(t, m.action(), "the recall still pending")
	assert.InDelta(t, 0, lastHookOf(m, "action")["asked"], 0, "the action leaves the questions to the hook of the message")
	m.server.answerRecall(1, ready)
	assert.Empty(t, <-written)

	assert.Equal(t, readyBlock, m.action())
	assert.InDelta(t, 0, lastHookOf(m, "action")["asked"], 0)
	message := lastHookOf(m, "user-message")
	assert.Equal(t, true, message["far"])
	assert.Equal(t, "ready", message["settled"])
	assert.Empty(t, m.action(), "delivered once")
}

func TestANearServerIsAskedByTheActionsAsTheHookOfTheMessageWatchesTheRecall(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecall(1, pending)

	written := m.recall(m.local("Why does the planner skip the beds?", "p-1"))
	m.waitAsked(1)
	assert.Empty(t, m.action())
	assert.InDelta(t, 1, lastHookOf(m, "action")["asked"], 0, "the action asks the server itself")
	m.server.answerRecall(1, ready)
	var delivered []string
	for range 3 {
		if block := m.action(); block != "" {
			delivered = append(delivered, block)
		}
	}
	assert.Empty(t, <-written, "the hook of the message stops once the recall is delivered")

	assert.Equal(t, []string{readyBlock}, delivered, "the recall, once, whoever asked")
}

func TestTheHookOfAMessageAsksAgainAQuestionTheServerLeftWithoutAnswer(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Budgets.Async = 50 * time.Millisecond
	m.server.answerRecall(1, ready)
	asking := m.server.gateRoute("recall")

	written := m.recall(m.local("Why does the planner skip the beds?", "p-1"))
	asking.waitArrived(t)
	asking.waitArrived(t)
	close(asking.open)
	assert.Empty(t, <-written)

	message := lastHookOf(m, "user-message")
	assert.Equal(t, "ready", message["settled"])
	assert.Greater(t, message["polled"], 1.0)
	assert.Equal(t, readyBlock, m.action())
}

func TestTheHookOfAMessageAsksAgainAQuestionTheServerFailedAt(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecall(1, ready)
	m.server.failRecalls(http.StatusServiceUnavailable)

	assert.Empty(t, <-m.recall(m.local("Why does the planner skip the beds?", "p-1")))

	message := lastHookOf(m, "user-message")
	assert.Equal(t, "ready", message["settled"])
	assert.InDelta(t, 2, message["polled"], 0)
	assert.Equal(t, readyBlock, m.action())
}

func TestTheHookOfAMessageLetsGoARecallTheServerKeepsFailingAt(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecall(1, ready)
	m.server.failRecalls(http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusInternalServerError)

	assert.Empty(t, <-m.recall(m.local("Why does the planner skip the beds?", "p-1")))

	message := lastHookOf(m, "user-message")
	assert.Equal(t, "failed", message["settled"])
	assert.InDelta(t, 3, message["polled"], 0, "a question the server fails at, asked three times at most")
}

func TestTheHookOfAMessageWatchesItsRecallWithinItsBudget(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Budgets.Watch = 100 * time.Millisecond
	m.server.answerRecall(1, pending)

	written := m.recall(m.local("Why does the planner skip the beds?", "p-1"))
	select {
	case out := <-written:
		assert.Empty(t, out)
	case <-time.After(10 * time.Second):
		t.Fatal("the hook of the message outlives its budget")
	}

	message := lastHookOf(m, "user-message")
	assert.Greater(t, message["polled"], 0.0)
	assert.NotContains(t, message, "settled")
	state, err := os.ReadFile(m.statePath())
	require.NoError(t, err)
	assert.JSONEq(t, `[{"turn": 1}]`, recallsOf(t, state), "the recall kept, without an answer, for the actions")
}

func TestARecordForgottenSinceTheAnswerKeptIsNotDeliveredByANearServer(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecall(1, ready)

	assert.Empty(t, <-m.recall(m.local("Why does the planner skip the beds?", "p-1")))
	require.Equal(t, "ready", lastHookOf(m, "user-message")["settled"])
	m.server.answerRecall(1, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_EMPTY})

	assert.Empty(t, m.action(), "the answer of the server, without the record forgotten since")
	data, err := os.ReadFile(m.statePath())
	require.NoError(t, err)
	assert.NotContains(t, string(data), "recalls", "the action let the recall go")
}

func TestANearServerThatLeavesTheQuestionOfAnActionWithoutAnswerDeliversTheAnswerKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Budgets.Recall = 50 * time.Millisecond
	m.server.answerRecall(1, ready)
	assert.Empty(t, <-m.recall(m.local("Why does the planner skip the beds?", "p-1")))
	m.server.holdRoute("recall", true)

	assert.Equal(t, readyBlock, m.action())
	assert.InDelta(t, 1, lastHookOf(m, "action")["asked"], 0)
}

func TestARecordForgottenOnTheMachineIsStruckFromTheAnswersKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Budgets.Recall = 100 * time.Millisecond
	m.server.slow(300*time.Millisecond, 0)
	two, ok := proto.Clone(ready).(*rememberv1.GetRecallResponse)
	require.True(t, ok)
	two.Items = append(two.Items, &rememberv1.RecallItem{Id: 91003, FirstLine: "The beds of the tests all have a crop."})
	m.server.answerRecall(1, two)
	assert.Empty(t, <-m.recall(m.local("Why does the planner skip the beds?", "p-1")))
	require.Equal(t, true, lastHookOf(m, "user-message")["far"])

	require.NoError(t, hook.ForgetRecord(t.Context(), m.home, 91002))

	block := m.action()
	assert.NotContains(t, block, "#91002")
	assert.Contains(t, block, "#91003")
	assert.InDelta(t, 0, lastHookOf(m, "action")["asked"], 0)
}

func TestForgettingARecordOnAMachineWithoutSessionsKeepsItsTombstone(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	require.NoError(t, hook.ForgetRecord(t.Context(), home, 91002))

	data, err := os.ReadFile(filepath.Join(home.ClientDir(), "forgotten"))
	require.NoError(t, err)
	assert.Contains(t, string(data), `"91002"`, "for an answer that arrives once the machine has sessions")
}

func TestARecallTheServerDoesNotKnowIsNoRecall(t *testing.T) {
	t.Parallel()
	m := newMachine(t)

	assert.Empty(t, <-m.recall(m.local("Why does the planner skip the beds?", "p-1")))

	assert.Equal(t, "failed", lastHookOf(m, "user-message")["settled"])
	asked := len(m.server.asked())
	assert.Empty(t, m.action())
	assert.Len(t, m.server.asked(), asked+1, "the action of a near server asks once more")
	data, err := os.ReadFile(m.statePath())
	require.NoError(t, err)
	assert.NotContains(t, string(data), "recalls", "the action let the recall go")
}

func TestTheHookOfAMessageStopsWatchingOnceTheSessionEnded(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecall(1, pending)

	written := m.recall(m.local("Why does the planner skip the beds?", "p-1"))
	m.waitAsked(1)
	m.answer("Because they have no crop.")
	m.end("prompt_input_exit")

	select {
	case <-written:
	case <-time.After(m.parts.Budgets.Watch / 2):
		t.Fatal("the hook of the message still watches a recall the session let go")
	}
	_, err := os.Stat(m.statePath())
	assert.ErrorIs(t, err, fs.ErrNotExist, "the state of the session stays forgotten")
}

// hookHelper is what the helper process of TestKillingTheHookOfAMessageAsItWatchesLeavesAState
// reads of its environment: the arguments of `remember hook`.
type hookHelper struct {
	Args string `env:"REMEMBER_TEST_HOOK_HELPER"`
}

func TestKillingTheHookOfAMessageAsItWatchesLeavesAState(t *testing.T) {
	m := newCommandMachine(t)
	m.server.answerRecall(1, pending)
	input := m.local("Why does the planner skip the beds?", "p-1")
	m.flush()
	data, err := json.Marshal(input)
	require.NoError(t, err)
	asking := m.server.gateRoute("recall")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHelperProcessRunsAHook$") //nolint:gosec // the test binary itself
	cmd.Env = append(config.Environ(), "REMEMBER_TEST_HOOK_HELPER=user-message --async --watch")
	cmd.Stdin = bytes.NewReader(data)
	require.NoError(t, cmd.Start())

	asking.waitArrived(t)
	require.NoError(t, cmd.Process.Kill(), "the hook killed as it waits for the server, as claude -p does")
	_ = cmd.Wait()

	state, err := os.ReadFile(m.statePath())
	require.NoError(t, err)
	assert.JSONEq(t, `[{"turn": 1}]`, recallsOf(t, state), "the recall kept, without an answer")
	m.server.answerRecall(1, ready)
	close(asking.open)
	assert.Equal(t, readyBlock, m.action(), "the actions of a near server ask for it")
}

// recallsOf returns the recalls a state holds, as JSON.
func recallsOf(t *testing.T, state []byte) string {
	t.Helper()
	var s struct {
		Recalls json.RawMessage `json:"recalls"`
	}
	require.NoError(t, json.Unmarshal(state, &s))
	return string(s.Recalls)
}

// TestHelperProcessRunsAHook is the process TestKillingTheHookOfAMessageAsItWatchesLeavesAState
// starts: it runs `remember hook` with the arguments it is given, the event on its input.
func TestHelperProcessRunsAHook(t *testing.T) {
	h, err := config.Load[hookHelper]()
	require.NoError(t, err)
	if h.Args == "" {
		t.Skip("a helper of TestKillingTheHookOfAMessageAsItWatchesLeavesAState")
	}
	cmd := hook.Command()
	cmd.SetArgs(strings.Fields(h.Args))
	require.NoError(t, cmd.ExecuteContext(t.Context()))
}
