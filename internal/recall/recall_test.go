package recall_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/recall"
	"github.com/hubloo/remember/internal/records"
)

func message() recall.Message {
	return recall.Message{Session: records.SessionKey{Agent: "claude-code", ID: "s1"}, Turn: 3, Text: "fix the recap"}
}

func TestARecallIsNamedByItsSessionAndItsTurn(t *testing.T) {
	assert.Equal(t, recall.Key{Session: "s1", Turn: 3}, message().Key())
}

func TestAMessageNeedsItsSessionItsTurnAndItsText(t *testing.T) {
	require.NoError(t, message().Validate())
	cases := map[string]func(m *recall.Message){
		"no session": func(m *recall.Message) { m.Session.ID = "" },
		"no agent":   func(m *recall.Message) { m.Session.Agent = " " },
		"turn 0":     func(m *recall.Message) { m.Turn = 0 },
		"no text":    func(m *recall.Message) { m.Text = " \n" },
	}
	for name, change := range cases {
		m := message()
		change(&m)
		assert.ErrorIs(t, m.Validate(), recall.ErrInvalidRecall, name)
	}
}

func TestOnlyAnAnswerOtherThanPendingDeliversARecall(t *testing.T) {
	for _, s := range []recall.State{recall.StateReady, recall.StateEmpty, recall.StateFailed} {
		assert.True(t, s.Delivered(), s)
	}
	for _, s := range []recall.State{recall.StatePending, recall.StateNotFound} {
		assert.False(t, s.Delivered(), s)
	}
}
