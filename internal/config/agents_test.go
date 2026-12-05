package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
)

func TestLoadAgentsReadsTheFolderOfClaudeCode(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/Users/you/.claude-work/")

	agents, err := config.LoadAgents()

	require.NoError(t, err)
	assert.Equal(t, config.Agents{ClaudeCode: "/Users/you/.claude-work"}, agents)
}

func TestLoadAgentsLeavesTheDefaultFolderEmpty(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	agents, err := config.LoadAgents()

	require.NoError(t, err)
	assert.Equal(t, config.Agents{}, agents)
}

func TestLoadAgentsRefusesARelativeFolder(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", ".claude-work")

	_, err := config.LoadAgents()

	require.ErrorIs(t, err, config.ErrInvalidAgentFolder)
	require.ErrorContains(t, err, "CLAUDE_CONFIG_DIR")
}

func TestAgentsTellTheFolderOfAnAgentByItsName(t *testing.T) {
	agents := config.Agents{ClaudeCode: "/Users/you/.claude-work"}

	assert.Equal(t, "/Users/you/.claude-work", agents.Folder("claude-code"))
	assert.Empty(t, agents.Folder("codex"))
}
