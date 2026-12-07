package claudecode_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

// allEvents are the events Setup installs a hook of Remember at.
var allEvents = []string{"SessionStart", "UserPromptSubmit", "PostToolBatch", "Stop", "StopFailure", "SessionEnd"}

func TestTheStatusOfSettingsOfTheUserAloneMissesEverything(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	write(t, h.config, userConfig)

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Equal(t, agent.Status{Missing: allEvents, Files: []string{h.settings, h.config}}, status)
}

func TestTheStatusAfterSetupIsComplete(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Equal(t, agent.Status{Server: true, MemoryOff: true, Programs: []string{program}, Files: []string{h.settings, h.config}}, status)
	assert.True(t, status.SetUp())
}

func TestTheStatusOfTheHooksOfAnOlderSetupIsOutdated(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	h.asAnOlderSetup(t)

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Empty(t, status.Missing)
	assert.True(t, status.Outdated)
	assert.False(t, status.SetUp())
}

func TestTheStatusOfTheMemoryAnOlderSetupTurnedOffIsOutdated(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	h.setup(t, program)
	h.asASetupWithoutTheVariable(t)

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.False(t, status.MemoryOff)
	assert.True(t, status.MemoryOutdated)
	assert.False(t, status.Outdated, "the hooks are as setup installs them")
	assert.False(t, status.SetUp())
}

func TestTheStatusOfTheMemoryTheVariableTurnsOnIsOn(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, h.settings, strings.Replace(read(t, h.settings), `"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"`, `"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "0"`, 1))

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.False(t, status.MemoryOff)
	assert.False(t, status.MemoryOutdated, "the variable is the user's")
	assert.False(t, status.SetUp())
}

func TestTheStatusReadsTheVariableOfTheMemoryAsClaudeCodeDoes(t *testing.T) {
	const (
		off      = "off"
		outdated = "outdated"
		on       = "on"
	)
	for settings, want := range map[string]string{
		`{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "true"}}`:  off,
		`{"env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": " Yes "}}`:                             off,
		`{"autoMemoryEnabled": true, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}}`:      off,
		`{"autoMemoryEnabled": true, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "ON"}}`:     off,
		`{"autoMemoryEnabled": false}`:                                                      outdated,
		`{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": ""}}`:      outdated,
		`{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "maybe"}}`: outdated,
		`{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": 1}}`:       outdated,
		`{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "False"}}`: on,
		`{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": " no "}}`:  on,
		`{"autoMemoryEnabled": true, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": ""}}`:       on,
		`{}`: on,
	} {
		h := newHome(t)
		write(t, h.settings, settings)

		status, err := h.agent.Status(t.Context())

		require.NoError(t, err)
		assert.Equal(t, want == off, status.MemoryOff, settings)
		assert.Equal(t, want == outdated, status.MemoryOutdated, settings)
	}
}

func TestTheStatusOfAHookOfAMessageWithTheTimeoutOfAnOlderSetupIsOutdated(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, h.settings, strings.Replace(read(t, h.settings), `"timeout": 60`, `"timeout": 10`, 1))

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Empty(t, status.Missing)
	assert.True(t, status.Outdated)
}

func TestTheStatusOfAHookOfAMessageThatDoesNotWatchItsRecallIsOutdated(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, h.settings, strings.Replace(read(t, h.settings), "user-message --async --watch", "user-message --async", 1))

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Empty(t, status.Missing)
	assert.True(t, status.Outdated)
}

func TestTheStatusOfAMessageWithOneOfItsHooksIsOutdated(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, h.settings, strings.Replace(read(t, h.settings), "/opt/remember/bin/remember hook user-message --local", "say asked", 1))

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Empty(t, status.Missing, "the message runs a hook of Remember")
	assert.True(t, status.Outdated)
}

func TestTheStatusOfAHookSetupNoLongerInstallsIsOutdated(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, h.settings, strings.Replace(read(t, h.settings), `"hooks": {`,
		`"hooks": {"PreToolUse": [{"hooks": [{"type": "command", "command": "/opt/remember/bin/remember hook action"}]}],`, 1))

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Empty(t, status.Missing)
	assert.True(t, status.Outdated)
}

func TestTheStatusNamesTheProgramOfAHookAtAnEventSetupDoesNotUse(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": {"PostToolUse": [{"hooks": [{"type": "command", "command": "/usr/local/bin/remember hook action"}]}]}}`)

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []string{"/usr/local/bin/remember"}, status.Programs, "the hook runs at each action")
	assert.Equal(t, allEvents, status.Missing)
	assert.True(t, status.Outdated)
}

func TestTheStatusNamesAHookTheUserTookAway(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, h.settings, `{"autoMemoryEnabled": true, "hooks": {"SessionStart": [{"hooks": [`+
		`{"type": "command", "command": "/opt/remember/bin/remember hook session-start"},`+
		`{"type": "command", "command": "/opt/remember/bin/remember hook user-message"}]}]}}`)

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []string{"UserPromptSubmit", "PostToolBatch", "Stop", "StopFailure", "SessionEnd"}, status.Missing,
		"a hook of another moment does not count")
	assert.False(t, status.MemoryOff)
	assert.False(t, status.SetUp())
}

func TestTheStatusNamesEachProgramOfRemember(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	moved := "/usr/local/bin/remember"
	write(t, h.settings, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "`+moved+` hook turn-end"}]}]}}`)

	status, err := h.agent.Status(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []string{program, moved}, status.Programs, "the server runs the first, the hooks the other")
	assert.True(t, status.Server)
}

func TestTheStatusReadsTheFolderTheUserMovedTheSettingsTo(t *testing.T) {
	h := newHome(t)
	moved := filepath.Join(t.TempDir(), "claude")
	folders := agent.Folders{Home: h.folders.Home, Config: moved}
	_, err := h.with(agent.Folders{Home: h.folders.Home, Config: moved, State: h.folders.State}).
		Setup(t.Context(), agent.SetupOptions{Program: program})
	require.NoError(t, err)

	status, err := claudecode.New(folders).Status(t.Context())

	require.NoError(t, err)
	assert.True(t, status.SetUp(), "%+v", status)
	assert.Equal(t, []string{filepath.Join(moved, "settings.json"), filepath.Join(moved, ".claude.json")}, status.Files)
}

func TestTheStatusOfSettingsThatCannotBeReadFails(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": []}`)

	_, err := h.agent.Status(t.Context())

	require.ErrorIs(t, err, agent.ErrInvalidSettings)
}

func TestTheStatusOfAnEnvThatIsNotAnObjectFails(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"autoMemoryEnabled": false, "env": "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1"}`)

	_, err := h.agent.Status(t.Context())

	require.ErrorIs(t, err, agent.ErrInvalidSettings)
}

func TestTheStatusOfHooksOfTheWrongShapeFails(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": {"Stop": {}}}`)

	_, err := h.agent.Status(t.Context())

	require.ErrorIs(t, err, agent.ErrInvalidSettings)
}

func TestTheStatusOfServersOfTheWrongShapeFails(t *testing.T) {
	h := newHome(t)
	write(t, h.config, `{"mcpServers": []}`)

	_, err := h.agent.Status(t.Context())

	require.ErrorIs(t, err, agent.ErrInvalidSettings)
}

func TestTheStatusOfARecordThatCannotBeReadFails(t *testing.T) {
	h := newHome(t)
	require.NoError(t, os.MkdirAll(filepath.Join(h.folders.State, "claude-code.json"), 0o700))

	_, err := h.agent.Status(t.Context())

	require.Error(t, err)
}
