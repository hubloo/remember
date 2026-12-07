package agent_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/agent"
)

func TestTheSettingsRunRememberWithAnyOfItsPrograms(t *testing.T) {
	missing := []string{"SessionStart", "Stop"}

	assert.False(t, agent.Status{Missing: missing, MemoryOff: true}.Runs(), "the memory off runs nothing")
	assert.True(t, agent.Status{Missing: missing, Programs: []string{"/opt/remember/bin/remember"}}.Runs(),
		"a hook or the server alone runs Remember")
	assert.True(t, agent.Status{Server: true, MemoryOff: true, Programs: []string{"/opt/remember/bin/remember"}}.Runs())
}
