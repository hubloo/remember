package hook_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/hubloo/remember/internal/client"
	clientmocks "github.com/hubloo/remember/internal/client/mocks"
	"github.com/hubloo/remember/internal/hook"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// enqueue appends to the queue of the session of m the traces of its next n turns, whose messages
// are message, "Next." when empty, as the ends of turns the server did not hear of left them.
func (m *machine) enqueue(n int, message string) {
	m.t.Helper()
	if message == "" {
		message = "Next."
	}
	for range n {
		m.turns++
		trace := &rememberv1.TurnTrace{Agent: "claude-code", SessionId: m.session, TurnIndex: uint32(m.turns), UserMessage: message}
		require.NoError(m.t, m.queue.Append(context.Background(), m.session, hook.TurnRecord(trace)))
	}
}

func TestTheQueueIsSentInBatchesOfAHundredTurns(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.enqueue(150, "Next.")

	m.start()

	require.Len(t, m.server.submitted, 2)
	assert.Len(t, m.server.submitted[0].GetTurns(), 100)
	assert.Len(t, m.server.submitted[1].GetTurns(), 50)
	assert.Zero(t, m.pending(session))
}

func TestTheQueueIsSentInBatchesOfFourMebibytes(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.enqueue(6, strings.Repeat("x", 900<<10))

	m.start()

	var sizes []int
	for _, req := range m.server.submitted {
		sizes = append(sizes, len(req.GetTurns()))
		assert.LessOrEqual(t, size(t, req), 4<<20)
	}
	assert.Equal(t, []int{4, 2}, sizes)
}

func TestTheTurnsTheServerRefusesLeaveTheQueue(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerTurns(func(req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int) {
		answer := &rememberv1.SubmitTurnsResponse{}
		for _, turn := range req.GetTurns() {
			key := &rememberv1.TurnKey{SessionId: turn.GetSessionId(), TurnIndex: turn.GetTurnIndex()}
			answer.Refused = append(answer.Refused, &rememberv1.RefusedTurn{Turn: key, Code: "INVALID_ARGUMENT"})
		}
		return answer, http.StatusOK
	})
	m.enqueue(1, "")

	m.start()

	assert.Len(t, m.server.submitted, 1)
	assert.Zero(t, m.pending(session))
}

func TestTheTurnsTheServerLeftStayInTheQueue(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.enqueue(3, "")
	m.server.answerTurns(func(req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int) {
		return acceptAll(&rememberv1.SubmitTurnsRequest{Turns: req.GetTurns()[:1]}), http.StatusOK
	})

	m.start()

	assert.Equal(t, []string{session + "/1", session + "/2", session + "/3", session + "/2", session + "/3", session + "/3"}, m.server.sent())
	assert.Zero(t, m.pending(session))
}

func TestAQueueTheServerSettlesNothingOfIsLeftForTheNextHook(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.enqueue(2, "")
	other := m.other()
	other.enqueue(1, "")
	m.server.answerTurns(func(req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int) {
		if req.GetTurns()[0].GetSessionId() == session {
			return &rememberv1.SubmitTurnsResponse{}, http.StatusOK
		}
		return acceptAll(req), http.StatusOK
	})

	m.start()

	assert.Equal(t, 2, m.pending(session))
	assert.Zero(t, m.pending(other.session), "the other queues are sent all the same")
}

func TestARequestRefusedWholeIsSentAgainInHalves(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.enqueue(4, "")
	m.server.answerTurns(func(req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int) {
		if len(req.GetTurns()) > 1 {
			return nil, http.StatusRequestEntityTooLarge
		}
		if req.GetTurns()[0].GetTurnIndex() == 1 {
			return nil, http.StatusBadRequest
		}
		return acceptAll(req), http.StatusOK
	})

	m.start()

	assert.Zero(t, m.pending(session), "the turn refused alone leaves the queue, the others are accepted")
	assert.Equal(t, []uint32{2, 3, 4}, accepted(m))
}

func TestATurnTheClientCannotSendLeavesTheQueueAlone(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.enqueue(3, "")
	server := clientmocks.NewClient(t)
	server.EXPECT().GetRecap(mock.Anything, mock.Anything).Return(&rememberv1.GetRecapResponse{}, nil)
	var sent [][]uint32
	server.EXPECT().SubmitTurns(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, error) {
		var turns []uint32
		for _, turn := range req.GetTurns() {
			turns = append(turns, turn.GetTurnIndex())
		}
		sent = append(sent, turns)
		if turns[0] == 1 {
			return nil, fmt.Errorf("submit the turns: %w", client.ErrInvalidTurn)
		}
		return acceptAll(req), nil
	})
	m.parts.Server = server

	m.start()

	assert.Zero(t, m.pending(session))
	assert.Equal(t, [][]uint32{{1, 2, 3}, {1}, {2, 3}}, sent, "the turn that cannot be sent alone leaves the queue")
}

func TestAQueueTheMachineCannotReadIsPassedOver(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	other := m.other()
	other.enqueue(1, "")
	require.NoError(t, os.Symlink(filepath.Join(m.home.Dir, "elsewhere"), filepath.Join(m.home.Queue(), session+".queue")))

	m.start()

	assert.Equal(t, []string{otherSession + "/1"}, m.server.sent())
}

func TestTheQueuesOtherSessionsLeftAreSentAfterThisOne(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	other := m.other()
	other.enqueue(2, "")
	m.enqueue(1, "")

	m.start()

	assert.Equal(t, []string{session + "/1", other.session + "/1", other.session + "/2"}, m.server.sent())
	assert.Zero(t, m.pending(other.session))
}

func TestARecordThisVersionCannotReadLeavesTheQueue(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, record := range []string{"", "x{}", "t{not json", "e[]"} {
		require.NoError(t, m.queue.Append(context.Background(), session, []byte(record)))
	}
	m.enqueue(1, "")

	m.start()

	assert.Equal(t, []string{session + "/1"}, m.server.sent())
	assert.Zero(t, m.pending(session))
}

func TestTheSendingAtTheStartOfASessionTakesWhatTheRecapLeft(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.enqueue(1, "")
	m.server.holdRoute("turns", true)
	m.parts.Budgets.Recap = 200 * time.Millisecond

	began := time.Now()
	m.start()

	assert.Less(t, time.Since(began), m.parts.Budgets.Send, "the budget of the recap, 200 ms, bounds the sending, not the budget of the sending")
	assert.Equal(t, 1, m.pending(session))
}

// accepted returns the indexes of the turns the server accepted, in order.
func accepted(m *machine) []uint32 {
	m.server.mu.Lock()
	defer m.server.mu.Unlock()
	var indexes []uint32
	for _, req := range m.server.submitted {
		if len(req.GetTurns()) == 1 && req.GetTurns()[0].GetTurnIndex() != 1 {
			indexes = append(indexes, req.GetTurns()[0].GetTurnIndex())
		}
	}
	return indexes
}

// size returns the size of the JSON of req.
func size(t *testing.T, req *rememberv1.SubmitTurnsRequest) int {
	t.Helper()
	data, err := protojson.Marshal(req)
	require.NoError(t, err)
	return len(data)
}
