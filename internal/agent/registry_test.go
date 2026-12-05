package agent_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/mocks"
)

func named(t *testing.T, name string) *mocks.Agent {
	t.Helper()
	a := mocks.NewAgent(t)
	a.EXPECT().Name().Return(name).Maybe()
	return a
}

func TestTheRegistryFindsAnAgentByItsName(t *testing.T) {
	codex, claude := named(t, "codex"), named(t, "claude-code")
	registry := agent.NewRegistry([]agent.Agent{codex, claude})

	got, err := registry.Get("claude-code")

	require.NoError(t, err)
	assert.Same(t, claude, got)
	assert.Equal(t, []string{"claude-code", "codex"}, registry.Names())
}

func TestAnUnknownAgentIsRefusedWithTheKnownOnes(t *testing.T) {
	registry := agent.NewRegistry([]agent.Agent{named(t, "claude-code")})

	_, err := registry.Get("cursor")

	require.ErrorIs(t, err, agent.ErrUnknownAgent)
	assert.Contains(t, err.Error(), `"cursor"`)
	assert.Contains(t, err.Error(), "claude-code")
}

func TestTheLastAgentOfANameWins(t *testing.T) {
	first, last := named(t, "claude-code"), named(t, "claude-code")
	registry := agent.NewRegistry([]agent.Agent{first, last})

	got, err := registry.Get("claude-code")

	require.NoError(t, err)
	assert.Same(t, last, got)
	assert.Equal(t, []string{"claude-code"}, registry.Names())
}
