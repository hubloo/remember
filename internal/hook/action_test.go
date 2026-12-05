package hook_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	clientmocks "github.com/hubloo/remember/internal/client/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestUserMessageReturnsWithinTheBudgetOfTheRecall(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.holdRoute("start", true)
	m.parts.Budgets.Recall = 200 * time.Millisecond

	began := time.Now()
	m.message("Why does the planner skip the beds?")

	assert.Less(t, time.Since(began), m.parts.Budgets.Hook, "the message waits for the budget of the recall, not of the hook")
	m.server.holdRoute("start", false)
	m.server.answerRecall(1, ready)
	assert.Equal(t, readyBlock, m.action(), "a recall the server may have started is asked for")
}

func TestActionDeliversTheRecallOnce(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, ready)

	assert.Equal(t, readyBlock, m.action())
	assert.Empty(t, m.action(), "delivered once")
	assert.Equal(t, []uint32{1}, m.server.asked(), "a recall delivered is no longer asked for")
}

func TestActionsTheAgentRunsAtOnceDeliverTheRecallOnce(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, ready)
	m.flush()
	m.parts.Log = zerolog.Nop()

	outs := make([]string, 8)
	var wg sync.WaitGroup
	for i := range outs {
		wg.Go(func() { outs[i] = m.action() })
	}
	wg.Wait()

	delivered := 0
	for _, out := range outs {
		if out != "" {
			assert.Equal(t, readyBlock, out)
			delivered++
		}
	}
	assert.Equal(t, 1, delivered, "one action alone prints the recall")
}

func TestActionAsksAgainWhileTheRecallIsPending(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING})

	assert.Empty(t, m.action())
	m.server.answerRecall(1, ready)

	assert.Equal(t, readyBlock, m.action())
}

func TestActionStopsAskingForARecallThatHoldsNothing(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]*rememberv1.GetRecallResponse{
		"empty":   {State: rememberv1.RecallState_RECALL_STATE_EMPTY},
		"failed":  {State: rememberv1.RecallState_RECALL_STATE_FAILED},
		"unknown": {State: rememberv1.RecallState(99)},
		"lost":    nil,
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.message("Why does the planner skip the beds?")
			if answer != nil {
				m.server.answerRecall(1, answer)
			}

			assert.Empty(t, m.action())
			assert.Empty(t, m.action())
			assert.Equal(t, []uint32{1}, m.server.asked())
		})
	}
}

func TestActionCarriesARecallNotDeliveredToTheFirstActionOfTheNextTurn(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING})
	assert.Empty(t, m.action())
	m.answer("Because they have no crop.")
	m.server.answerRecall(1, ready)
	m.message("fix it")
	m.server.answerRecall(2, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING})

	assert.Equal(t, strings.Replace(readyBlock, "this message", "the previous message", 1), m.action())
	assert.Empty(t, m.action())
	assert.Equal(t, []uint32{1, 1, 2, 2}, sorted(m.server.asked()), "the recall of the turn before is asked once")
}

func TestActionDropsTheRecallOfATurnBeforeTheLast(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.message("fix it")
	m.answer("Fixed.")
	m.message("and the tests?")
	m.server.answerRecall(1, ready)

	assert.Empty(t, m.action())
	assert.NotContains(t, m.server.asked(), uint32(1))
}

func TestActionWritesEachItemOnce(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.message("fix it")
	m.server.answerRecall(1, ready)
	m.server.answerRecall(2, &rememberv1.GetRecallResponse{
		State: rememberv1.RecallState_RECALL_STATE_READY,
		Items: append([]*rememberv1.RecallItem{{Id: 1204, Kind: rememberv1.Kind_KIND_FACT, FirstLine: "Prefers small commits.\n"}}, ready.GetItems()...),
	})

	added := m.action()

	assert.Equal(t, "Memory for the previous message:\n"+strings.SplitN(readyBlock, "\n", 2)[1]+
		"\n\nMemory for this message:\n- #1204 (fact) Prefers small commits.", added)
}

func TestActionWritesTheYearOfAnItemOfAnotherYear(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, &rememberv1.GetRecallResponse{
		State: rememberv1.RecallState_RECALL_STATE_READY,
		Items: []*rememberv1.RecallItem{{
			Id: 1204, Kind: rememberv1.Kind_KIND_FACT, FirstLine: "Prefers small commits.",
			CreatedAt: timestamppb.New(time.Date(2025, 12, 30, 18, 0, 0, 0, time.UTC)),
		}},
	})

	assert.Equal(t, "Memory for this message:\n- #1204 (fact · 30 Dec 2025) Prefers small commits.", m.action())
}

func TestAQuestionOfARecallThatPanicsDoesNotFailTheAgent(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	server := clientmocks.NewClient(t)
	server.EXPECT().GetRecall(mock.Anything, mock.Anything).Panic("a bug")
	m.parts.Server = server

	assert.NotPanics(t, func() { assert.Empty(t, m.action()) })
	assert.Contains(t, m.logs.String(), "PANICKED")
}

func TestActionGivesUpAfterTheServerMissedTheRecallThreeTimes(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.holdRoute("recall", true)
	m.parts.Budgets.Recall = 200 * time.Millisecond

	for range 3 {
		began := time.Now()
		assert.Empty(t, m.action())
		assert.Less(t, time.Since(began), m.parts.Budgets.Hook, "an action waits for the budget of a recall alone, not of the hook")
	}
	m.server.holdRoute("recall", false)
	m.server.answerRecall(1, ready)

	assert.Empty(t, m.action())
	assert.Empty(t, m.server.asked())
}

func TestActionAsksNothingWithoutARecallStarted(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecall(1, ready)

	assert.Empty(t, m.action())
	assert.Empty(t, m.server.asked())
}

func TestActionOfASubAgentAsksNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, ready)

	out := m.run("action", m.event("PostToolUse", map[string]any{"tool_name": "Bash", "agent_id": "sub-1"}))

	assert.Empty(t, out)
	assert.Empty(t, m.server.asked())
}

func TestAStateThatDoesNotReadIsNone(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	states, err := filepath.Glob(filepath.Join(m.home.ClientDir(), "sessions", "*.json"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(states[0], []byte("{"), 0o600))
	m.server.answerRecall(1, ready)

	assert.Empty(t, m.action())
}

func sorted(s []uint32) []uint32 {
	out := append([]uint32{}, s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
