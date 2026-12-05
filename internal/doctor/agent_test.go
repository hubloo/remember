package doctor_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/mocks"
)

// newAgent returns an agent named claude-code whose Find answers program and err.
func newAgent(t *testing.T, program doctor.Program, err error) *mocks.Agent {
	t.Helper()
	agent := mocks.NewAgent(t)
	agent.EXPECT().Name().Return("claude-code").Maybe()
	agent.EXPECT().Title().Return("Claude Code").Maybe()
	agent.EXPECT().Find(mock.Anything, "").Return(program, err).Maybe()
	agent.EXPECT().Status(mock.Anything).Return(setUp("/bin/sh"), nil).Maybe()
	return agent
}

func TestAgentCheckSaysWhereTheAgentIs(t *testing.T) {
	t.Parallel()
	check := doctor.NewAgentCheck(newAgent(t, doctor.Program{Path: "/opt/homebrew/bin/claude", Version: "2.1.336"}, nil))

	result := check.Run(t.Context())

	assert.Equal(t, "claude-code", check.Name())
	assert.Equal(t, doctor.OK("Claude Code 2.1.336 at /opt/homebrew/bin/claude"), result)
}

func TestAgentCheckSaysWhenTheVersionIsUnknown(t *testing.T) {
	t.Parallel()

	result := doctor.NewAgentCheck(newAgent(t, doctor.Program{Path: "/usr/local/bin/claude"}, nil)).Run(t.Context())

	assert.Equal(t, doctor.OK("Claude Code of an unknown version at /usr/local/bin/claude"), result)
}

func TestAgentCheckFailsAnAgentNotInstalled(t *testing.T) {
	t.Parallel()

	result := doctor.NewAgentCheck(newAgent(t, doctor.Program{}, doctor.ErrNotInstalled)).Run(t.Context())

	assert.Equal(t, doctor.Fail("Claude Code is not installed: no program of it in the PATH",
		"install Claude Code, then run `remember setup claude-code`"), result)
}

func TestAgentCheckFailsAnAgentThatCannotBeRead(t *testing.T) {
	t.Parallel()

	result := doctor.NewAgentCheck(newAgent(t, doctor.Program{}, errors.New("exit status 2"))).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "Claude Code cannot be read: exit status 2", result.Finding)
	assert.Contains(t, result.Fix, "install it again")
}
