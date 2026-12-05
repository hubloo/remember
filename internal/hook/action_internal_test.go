package hook

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestARecallIsSettledByTheAnswerKeptAsTheStateHoldsItNow(t *testing.T) {
	t.Parallel()
	kept := func(state rememberv1.RecallState, ids ...uint64) json.RawMessage {
		answer := &rememberv1.GetRecallResponse{State: state}
		for _, id := range ids {
			answer.Items = append(answer.Items, &rememberv1.RecallItem{Id: id})
		}
		data, err := keptAnswer(answer)
		require.NoError(t, err)
		return data
	}
	readyAnswer := kept(rememberv1.RecallState_RECALL_STATE_READY, 7)
	pending := &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING}
	for _, c := range []struct {
		name string
		// now is the recall as the state holds it once the action asked; asked, what the action
		// read of it and the answer it got.
		now      pendingRecall
		asked    asked
		ids      []uint64
		previous bool
	}{
		{
			name:  "the answer of the server, settled, without a record forgotten since the answer kept",
			now:   pendingRecall{Turn: 2, Answer: readyAnswer},
			asked: asked{recall: pendingRecall{Turn: 2}, answer: &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_EMPTY}},
		},
		{
			name:  "the answer kept, for a question without an answer",
			now:   pendingRecall{Turn: 2, Answer: readyAnswer},
			asked: asked{recall: pendingRecall{Turn: 2}, err: client.ErrUnreachable},
			ids:   []uint64{7},
		},
		{
			name:     "the answer kept while the question was asked, for the turn before still pending",
			now:      pendingRecall{Turn: 1, Answer: readyAnswer},
			asked:    asked{recall: pendingRecall{Turn: 1}, answer: pending},
			ids:      []uint64{7},
			previous: true,
		},
		{
			name:  "the answer kept as it is now, a record struck since it was read, for a far recall",
			now:   pendingRecall{Turn: 2, Far: true, Answer: kept(rememberv1.RecallState_RECALL_STATE_READY, 8)},
			asked: asked{recall: pendingRecall{Turn: 2, Far: true, Answer: kept(rememberv1.RecallState_RECALL_STATE_READY, 7, 8)}},
			ids:   []uint64{8},
		},
		{
			name:  "nothing, for the turn before still pending without an answer kept",
			now:   pendingRecall{Turn: 1},
			asked: asked{recall: pendingRecall{Turn: 1}, answer: pending},
		},
	} {
		s := state{Turn: 2, Recalls: []pendingRecall{c.now}}

		ready := settle(&s, []asked{c.asked}, func(error) {})

		var ids []uint64
		for _, d := range ready {
			assert.Equal(t, c.previous, d.previous, c.name)
			for _, item := range d.items {
				ids = append(ids, item.GetId())
			}
		}
		assert.Equal(t, c.ids, ids, c.name)
		assert.Empty(t, s.Recalls, c.name)
	}
}

func TestForgettingARecordLeavesAnAnswerKeptOfItAloneEmpty(t *testing.T) {
	t.Parallel()
	home := config.Home{Dir: t.TempDir()}
	h := New(Parts{Home: home})
	data, err := keptAnswer(&rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_READY, Items: []*rememberv1.RecallItem{{Id: 7}}})
	require.NoError(t, err)
	require.NoError(t, h.updateState(t.Context(), session, func(s *state) bool {
		s.Turn, s.Recalls = 1, []pendingRecall{{Turn: 1, Far: true, Answer: data}}
		return true
	}))

	require.NoError(t, ForgetRecord(t.Context(), home, 7))

	s, err := h.readState(session)
	require.NoError(t, err)
	require.Len(t, s.Recalls, 1)
	assert.Equal(t, rememberv1.RecallState_RECALL_STATE_EMPTY, answerOf(s.Recalls[0]).GetState())
	assert.Empty(t, answerOf(s.Recalls[0]).GetItems())
}
