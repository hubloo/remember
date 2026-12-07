package claudecode_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

func (h home) plug(t *testing.T, program string) agent.Plug {
	t.Helper()
	p, err := h.agent.Plug(t.Context(), agent.PlugOptions{Program: program})
	require.NoError(t, err)
	return p
}

// settingsHooks returns the hooks of the settings of Claude Code, as written.
func settingsHooks(t *testing.T, settings string) json.RawMessage {
	t.Helper()
	var content struct {
		Hooks json.RawMessage `json:"hooks"`
	}
	require.NoError(t, json.Unmarshal([]byte(read(t, settings)), &content))
	return content.Hooks
}

func TestThePlugIsWhatSetupInstalls(t *testing.T) {
	h := newHome(t)
	plug := h.plug(t, program)

	h.setup(t, program)

	assert.JSONEq(t, string(settingsHooks(t, h.settings)), string(plug.Hooks), "the hooks setup writes")
	var plugged map[string]any
	require.NoError(t, json.Unmarshal(plug.Servers, &plugged))
	assert.Equal(t, servers(t, h.config), plugged, "the MCP server setup registers")
	assert.Equal(t, map[string]any{"remember": rememberServer}, plugged)
	env := map[string]any{}
	for key, value := range plug.Env {
		env[key] = value
	}
	assert.Equal(t, variables(t, h.settings), env, "the variable setup writes to turn the memory off")
	assert.Equal(t, "2.1.118", plug.Minimum, "the oldest Claude Code setup installs Remember in")
	assert.False(t, plug.Present)
	assert.True(t, h.plug(t, program).Present)
}

func TestThePlugGivesTheHooksOfRememberAlone(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	write(t, h.config, userConfig)
	empty := newHome(t)

	plug := h.plug(t, program)

	assert.Equal(t, empty.plug(t, program), plug, "nothing of the settings of the user")
	assert.Equal(t, userSettings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing moved
	assert.Equal(t, userConfig, read(t, h.config))     //nolint:testifylint // the bytes: nothing moved
	assert.Empty(t, h.claude.calls(t), "it runs no claude")
}

func TestThePlugIsPresentWhereTheSettingsRunAnythingOfRemember(t *testing.T) {
	for name, c := range map[string]struct {
		settings, config string
		present          bool
	}{
		"a hook":         {settings: `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "/usr/local/bin/remember hook turn-end"}]}]}}`, present: true},
		"a hook by hand": {settings: `{"hooks": {"PostToolUse": [{"hooks": [{"type": "command", "command": "remember hook action"}]}]}}`, present: true},
		"another moment": {settings: `{"hooks": {"Notification": [{"hooks": [{"type": "command", "command": "remember hook action"}]}]}}`},
		"the MCP server": {config: `{"mcpServers": {"remember": {"type": "stdio", "command": "/usr/local/bin/remember", "args": ["mcp"]}}}`, present: true},
		"the memory off": {settings: `{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}}`},
		"another server": {config: `{"mcpServers": {"remember": {"type": "stdio", "command": "/opt/notes/bin/notes", "args": ["serve"]}}}`},
	} {
		h := newHome(t)
		if c.settings != "" {
			write(t, h.settings, c.settings)
		}
		if c.config != "" {
			write(t, h.config, c.config)
		}

		assert.Equal(t, c.present, h.plug(t, program).Present, name)
	}
}

func TestThePlugQuotesAProgramWithSpacesInTheHooksAlone(t *testing.T) {
	h := newHome(t)
	const spaced = "/Users/Jo O'Neil/go/bin/remember"

	plug := h.plug(t, spaced)

	assert.Contains(t, string(plug.Hooks), `"command":"'/Users/Jo O'\\''Neil/go/bin/remember' hook action"`)
	assert.Contains(t, string(plug.Servers), `"command":"/Users/Jo O'Neil/go/bin/remember"`)
}

func TestThePlugReadsTheFolderTheUserMovedTheSettingsTo(t *testing.T) {
	h := newHome(t)
	moved := filepath.Join(t.TempDir(), "claude")
	_, err := h.with(agent.Folders{Home: h.folders.Home, Config: moved, State: h.folders.State}).
		Setup(t.Context(), agent.SetupOptions{Program: program})
	require.NoError(t, err)

	there, err := claudecode.New(agent.Folders{Home: h.folders.Home, Config: moved}).Plug(t.Context(), agent.PlugOptions{Program: program})
	require.NoError(t, err)

	assert.True(t, there.Present)
	assert.False(t, h.plug(t, program).Present, "the settings in the home folder do not run Remember")
}

func TestThePlugOfSettingsThatCannotBeReadFails(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": []}`)

	_, err := h.agent.Plug(t.Context(), agent.PlugOptions{Program: program})

	require.ErrorIs(t, err, agent.ErrInvalidSettings)
}
