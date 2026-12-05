package agent_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
)

func TestEveryMomentIsReadByItsName(t *testing.T) {
	for _, moment := range agent.Moments() {
		got, err := agent.ParseMoment(string(moment))

		require.NoError(t, err)
		assert.Equal(t, moment, got)
	}
}

func TestTheMomentsFollowASession(t *testing.T) {
	assert.Equal(t, []agent.Moment{"session-start", "user-message", "action", "turn-end", "session-end"}, agent.Moments())
}

func TestAnUnknownMomentIsRefused(t *testing.T) {
	_, err := agent.ParseMoment("PreToolUse")

	require.ErrorIs(t, err, agent.ErrUnknownMoment)
	assert.Contains(t, err.Error(), "PreToolUse")
}

func TestOnlyTheMomentsTheAgentReadsTakeContext(t *testing.T) {
	takes := map[agent.Moment]bool{}
	for _, moment := range agent.Moments() {
		takes[moment] = moment.TakesContext()
	}

	assert.Equal(t, map[agent.Moment]bool{
		agent.MomentSessionStart: true,
		agent.MomentUserMessage:  true,
		agent.MomentAction:       true,
		agent.MomentTurnEnd:      false,
		agent.MomentSessionEnd:   false,
	}, takes)
}

func TestAChangeWithFilesChanged(t *testing.T) {
	assert.False(t, agent.Change{}.Changed())
	assert.True(t, agent.Change{Files: []string{"settings.json"}}.Changed())
}
