package doctor_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/mocks"
)

// settingsFile is the file of the settings of Claude Code of the tests.
const settingsFile = "/Users/you/.claude/settings.json"

// withStatus is Claude Code, Remember standing in its settings as status says, or err.
func withStatus(t *testing.T, status agent.Status, err error) *mocks.Agent {
	t.Helper()
	a := mocks.NewAgent(t)
	a.EXPECT().Name().Return("claude-code").Maybe()
	a.EXPECT().Title().Return("Claude Code").Maybe()
	a.EXPECT().Status(mock.Anything).Return(status, err)
	return a
}

// setUp is the status of Remember set up in full, running program.
func setUp(program string) agent.Status {
	return agent.Status{Server: true, MemoryOff: true, Programs: []string{program}, Files: []string{settingsFile, "/Users/you/.claude.json"}}
}

func TestSetupCheckPassesRememberSetUpInFull(t *testing.T) {
	t.Parallel()
	prog := program(t)
	check := doctor.NewSetupCheck(withStatus(t, setUp(prog), nil))

	result := check.Run(t.Context())

	assert.Equal(t, "setup", check.Name())
	assert.Equal(t, doctor.OK("Claude Code runs the hooks and the MCP server of "+prog+", its own memory off ("+settingsFile+")"), result)
}

func TestSetupCheckFailsAnAgentWithoutRemember(t *testing.T) {
	t.Parallel()
	status := agent.Status{Missing: []string{"SessionStart", "Stop"}, Files: []string{settingsFile}}

	result := doctor.NewSetupCheck(withStatus(t, status, nil)).Run(t.Context())

	assert.Equal(t, doctor.Fail("Claude Code does not run Remember ("+settingsFile+"): nothing of its sessions is remembered",
		"run `remember setup claude-code`"), result)
}

func TestSetupCheckNamesWhatIsMissing(t *testing.T) {
	t.Parallel()
	prog := program(t)
	status := setUp(prog)
	status.Missing = []string{"Stop", "SessionEnd"}
	status.Server = false

	result := doctor.NewSetupCheck(withStatus(t, status, nil)).Run(t.Context())

	assert.Equal(t, doctor.Fail("Claude Code ("+settingsFile+"): its hooks miss Remember at Stop, SessionEnd; "+
		"the MCP server of Remember is not registered", "run `remember setup claude-code`"), result)
}

func TestSetupCheckFailsProgramsThatMovedOrWentAway(t *testing.T) {
	t.Parallel()
	prog := program(t)
	status := setUp(prog)
	status.Programs = []string{prog, "/gone/remember"}

	result := doctor.NewSetupCheck(withStatus(t, status, nil)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "Claude Code ("+settingsFile+"): it runs several programs of Remember: "+prog+", /gone/remember; "+
		"it runs /gone/remember, which is not there", result.Finding)
}

func TestSetupCheckAsksToSetUpAgainOverTheHooksOfAnOlderSetup(t *testing.T) {
	t.Parallel()
	status := setUp(program(t))
	status.Outdated = true

	result := doctor.NewSetupCheck(withStatus(t, status, nil)).Run(t.Context())

	assert.Equal(t, doctor.Warn("Claude Code runs Remember ("+settingsFile+"), but its hooks of Remember are not those this setup installs",
		"run `remember setup claude-code` again"), result)
}

func TestSetupCheckAsksToSetUpAgainOverTheMemoryAnOlderSetupTurnedOff(t *testing.T) {
	t.Parallel()
	status := setUp(program(t))
	status.MemoryOff = false
	status.MemoryOutdated = true

	result := doctor.NewSetupCheck(withStatus(t, status, nil)).Run(t.Context())

	assert.Equal(t, doctor.Warn("Claude Code runs Remember ("+settingsFile+"), but its own memory is off only in the sessions whose "+
		"environment leaves it off: the two may remember twice", "run `remember setup claude-code` again"), result)
}

func TestSetupCheckWarnsOfTheMemoryOfTheAgentOn(t *testing.T) {
	t.Parallel()
	status := setUp(program(t))
	status.MemoryOff = false
	status.Files = nil

	result := doctor.NewSetupCheck(withStatus(t, status, nil)).Run(t.Context())

	assert.Equal(t, doctor.Warn("Claude Code runs Remember, but its own memory is on: the two would remember twice",
		"run `remember setup claude-code`"), result)
}

func TestSetupCheckFailsSettingsItCannotRead(t *testing.T) {
	t.Parallel()

	result := doctor.NewSetupCheck(withStatus(t, agent.Status{}, errors.New("INVALID_SETTINGS: settings.json"))).Run(t.Context())

	assert.Equal(t, doctor.Fail("the settings of Claude Code cannot be read: INVALID_SETTINGS: settings.json",
		"correct the file it names, then run `remember setup claude-code`"), result)
}
