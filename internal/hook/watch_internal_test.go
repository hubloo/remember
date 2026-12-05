package hook

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// session is the id of the session of the tests.
const session = "5f0c2a1e-7b3d-4c8e-9a61-2d4f6b8e0c13"

func TestTheAnswerOfARecallIsKeptForTheRecallTheStateStillAwaits(t *testing.T) {
	t.Parallel()
	ready := &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_READY, Items: []*rememberv1.RecallItem{{Id: 7}}}
	for _, c := range []struct {
		name    string
		state   state
		recalls []pendingRecall
	}{
		{"awaited", state{Turn: 1, Recalls: []pendingRecall{{Turn: 1, Far: true}}}, []pendingRecall{{Turn: 1, Far: true, Answer: []byte(`{"state":"RECALL_STATE_READY","items":[{"id":"7"}]}`)}}},
		{"delivered already", state{Turn: 1, Delivered: 1}, nil},
		{"answered already", state{Turn: 1, Recalls: []pendingRecall{{Turn: 1, Answer: []byte(`{"state":"RECALL_STATE_EMPTY"}`)}}}, []pendingRecall{{Turn: 1, Answer: []byte(`{"state":"RECALL_STATE_EMPTY"}`)}}},
	} {
		h := New(Parts{Home: config.Home{Dir: t.TempDir()}})
		require.NoError(t, h.updateState(t.Context(), session, func(s *state) bool { *s = c.state; return true }), c.name)

		require.NoError(t, h.keepAnswer(t.Context(), session, 1, ready), c.name)

		s, err := h.readState(session)
		require.NoError(t, err)
		require.Len(t, s.Recalls, len(c.recalls), c.name)
		for i, want := range c.recalls {
			assert.Equal(t, want.Turn, s.Recalls[i].Turn, c.name)
			assert.Equal(t, want.Far, s.Recalls[i].Far, c.name)
			assert.JSONEq(t, string(want.Answer), string(s.Recalls[i].Answer), c.name)
		}
	}
}

func TestTheAnswerOfARecallAStateKeepsIsBound(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", maxKeptText)
	answer := &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_READY}
	for range maxKeptItems + 3 {
		answer.Items = append(answer.Items, &rememberv1.RecallItem{Id: 1, FirstLine: long, Takeaway: long})
	}

	data, err := keptAnswer(answer)
	require.NoError(t, err)

	kept := answerOf(pendingRecall{Answer: data})
	require.Len(t, kept.GetItems(), maxKeptItems)
	for _, item := range kept.GetItems() {
		for _, text := range []string{item.GetFirstLine(), item.GetTakeaway()} {
			assert.LessOrEqual(t, len(text), maxKeptText)
			assert.Greater(t, len(text), maxKeptText-utf8.UTFMax)
			assert.True(t, utf8.ValidString(text))
		}
	}
	assert.Len(t, answer.GetItems(), maxKeptItems+3, "the answer itself is left as it is")
	assert.Len(t, answer.GetItems()[0].GetTakeaway(), 2*maxKeptText)
}

func TestTheAnswerOfARecallAStateKeepsIsBoundAsWrittenItsCharactersEscaped(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"<", ">", "&", "\u2028", "\u2029", "\x01", "\""} {
		answer := &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_READY}
		for id := range uint64(maxKeptItems) {
			long := strings.Repeat(text, maxKeptText/len(text))
			answer.Items = append(answer.Items, &rememberv1.RecallItem{Id: id + 1, FirstLine: long, Takeaway: long})
		}

		data, err := keptAnswer(answer)
		require.NoError(t, err)

		written, err := json.Marshal(data)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(written), maxKeptAnswer, "%q", text)
		kept := answerOf(pendingRecall{Answer: data})
		assert.NotEmpty(t, kept.GetItems(), "%q", text)
		assert.Equal(t, uint64(1), kept.GetItems()[0].GetId(), "the first items kept, %q", text)
	}
}

func TestAStateThatKeepsTheAnswersOfThreeRecallsOfEscapedTextsStillReads(t *testing.T) {
	t.Parallel()
	h := New(Parts{Home: config.Home{Dir: t.TempDir()}})
	answer := &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_READY}
	for id := range uint64(maxKeptItems) {
		long := strings.Repeat("<", 3*maxKeptText)
		answer.Items = append(answer.Items, &rememberv1.RecallItem{Id: id + 1, FirstLine: long, Takeaway: long})
	}
	folder := "/" + strings.Repeat("<", 1<<10)
	require.NoError(t, h.updateState(t.Context(), session, func(s *state) bool {
		s.Folder, s.Turn = folder, 2
		s.Recalls = []pendingRecall{{Turn: 1}, {Turn: 2}, {Turn: 3}}
		return true
	}))

	for turn := 1; turn <= 3; turn++ {
		require.NoError(t, h.keepAnswer(t.Context(), session, turn, answer))
	}

	s, err := h.readState(session)
	require.NoError(t, err)
	assert.Equal(t, folder, s.Folder)
	require.Len(t, s.Recalls, 3)
	for _, p := range s.Recalls {
		assert.NotEmpty(t, answerOf(p).GetItems(), "turn %d", p.Turn)
	}
	require.NoError(t, h.updateState(t.Context(), session, func(s *state) bool { s.Turn = 3; return true }))
}

func TestAnAnswerAStateKeepsThatDoesNotReadIsNoRecall(t *testing.T) {
	t.Parallel()

	answer := answerOf(pendingRecall{Turn: 1, Answer: []byte(`{"state": 12, "items": "none"}`)})

	assert.Equal(t, rememberv1.RecallState_RECALL_STATE_FAILED, answer.GetState())
}
