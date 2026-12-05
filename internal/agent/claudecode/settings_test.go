package claudecode_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
)

// program is the remember of the tests.
const program = "/opt/remember/bin/remember"

// userSettings are settings of Claude Code as a user has them: hooks of their own, the memory
// turned on, a number written as they wrote it.
const userSettings = `{
  "model": "opus",
  "autoMemoryEnabled": true,
  "permissions": {
    "allow": [
      "Bash(git status:*)"
    ]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Edit|Write",
        "hooks": [
          {
            "type": "command",
            "command": "check-edit && echo <ok>"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "say done"
          }
        ]
      }
    ]
  },
  "env": {
    "LEVEL": 1.50
  }
}
`

// userConfig is the configuration Claude Code keeps for a user, written without a final newline
// as Claude Code writes it, with an MCP server of the user's own.
const userConfig = `{
  "numStartups": 42,
  "autoUpdates": false,
  "mcpServers": {
    "garden-docs": {
      "type": "stdio",
      "command": "/opt/garden/bin/docs-server",
      "args": [],
      "env": {}
    }
  },
  "projects": {
    "/work/garden": {
      "allowedTools": [],
      "mcpServers": {}
    }
  }
}`

// home is the home folder of a test, its files, and the claude that registers the servers there.
type home struct {
	agent            agent.Agent
	folders          agent.Folders
	settings, config string
	claude           claude
}

func newHome(t *testing.T) home {
	t.Helper()
	folders := agent.Folders{Home: t.TempDir(), State: filepath.Join(t.TempDir(), "client")}
	h := home{
		folders:  folders,
		settings: filepath.Join(folders.Home, ".claude", "settings.json"),
		config:   filepath.Join(folders.Home, ".claude.json"),
		claude:   newClaude(t, "2.1.340"),
	}
	h.agent = h.with(folders)
	return h
}

// with returns Claude Code in other folders, run with the claude of the home.
func (h home) with(folders agent.Folders) agent.Agent {
	return h.claude.agent(folders)
}

// servers returns the MCP servers of a configuration of Claude Code.
func servers(t *testing.T, config string) map[string]any {
	t.Helper()
	var content struct {
		Servers map[string]any `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal([]byte(read(t, config)), &content))
	return content.Servers
}

// rememberServer is the MCP server of Remember of program, as Claude Code keeps it.
var rememberServer = map[string]any{"type": "stdio", "command": program, "args": []any{"mcp"}, "env": map[string]any{}}

func (h home) setup(t *testing.T, program string) agent.Change {
	t.Helper()
	change, err := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})
	require.NoError(t, err)
	return change
}

func (h home) remove(t *testing.T) agent.Change {
	t.Helper()
	change, err := h.agent.Remove(t.Context())
	require.NoError(t, err)
	return change
}

func TestSettingUpInstallsTheHooksTheServerAndTurnsTheMemoryOff(t *testing.T) {
	h := newHome(t)

	change := h.setup(t, program)

	assert.Equal(t, agent.Change{Files: []string{h.settings, h.config}}, change)
	//nolint:testifylint // the bytes: the file is written as Claude Code writes it
	assert.Equal(t, `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook session-start",
            "timeout": 10
          }
        ]
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook user-message --local",
            "timeout": 10
          }
        ]
      },
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook user-message --async --watch",
            "timeout": 60,
            "async": true
          }
        ]
      }
    ],
    "PostToolBatch": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook action",
            "timeout": 10
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook turn-end",
            "timeout": 30
          }
        ]
      }
    ],
    "StopFailure": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook turn-end",
            "timeout": 30
          }
        ]
      }
    ],
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook session-end --async",
            "timeout": 10,
            "async": true
          }
        ]
      }
    ]
  },
  "autoMemoryEnabled": false,
  "env": {
    "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"
  }
}
`, read(t, h.settings))
	assert.Equal(t, map[string]any{"remember": rememberServer}, servers(t, h.config))
}

func TestSettingUpKeepsEverythingElse(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	write(t, h.config, userConfig)

	h.setup(t, program)

	settings := read(t, h.settings)
	assert.True(t, strings.HasPrefix(settings, "{\n  \"model\": \"opus\",\n  \"autoMemoryEnabled\": false,\n  \"permissions\": {"), settings)
	assert.Contains(t, settings, `"command": "check-edit && echo <ok>"`)
	assert.Contains(t, settings, "\"env\": {\n    \"LEVEL\": 1.50,\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"1\"\n  }")
	assert.Less(t, strings.Index(settings, `"say done"`), strings.Index(settings, `hook turn-end`), "the hook of the user runs first")
	assert.Less(t, strings.Index(settings, `"PreToolUse"`), strings.Index(settings, `"SessionStart"`))
	assert.Equal(t, []string{"garden-docs", "remember"}, slices.Sorted(maps.Keys(servers(t, h.config))))
	assert.Contains(t, read(t, h.config), `"numStartups": 42`)
}

func TestTheMemoryAlreadyOffStaysOff(t *testing.T) {
	h := newHome(t)
	const settings = "{\n  \"autoMemoryEnabled\": false\n}\n"
	write(t, h.settings, settings)

	h.setup(t, program)
	h.remove(t)

	assert.Equal(t, settings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
}

// variables returns the env of the settings of Claude Code.
func variables(t *testing.T, settings string) map[string]any {
	t.Helper()
	var content struct {
		Env map[string]any `json:"env"`
	}
	require.NoError(t, json.Unmarshal([]byte(read(t, settings)), &content))
	return content.Env
}

func TestTheVariableOfTheMemoryTurnsItOffAndIsPutBack(t *testing.T) {
	for _, c := range []struct {
		settings string
		env      map[string]any
	}{
		{
			settings: "{\n  \"autoMemoryEnabled\": false\n}\n",
			env:      map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"env\": {}\n}\n",
			env:      map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"env\": {\n    \"LEVEL\": \"1\"\n  },\n  \"model\": \"opus\"\n}\n",
			env:      map[string]any{"LEVEL": "1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"0\",\n    \"LEVEL\": \"1\"\n  }\n}\n",
			env:      map[string]any{"LEVEL": "1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"1\"\n  }\n}\n",
			env:      map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"autoMemoryEnabled\": false,\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"\"\n  }\n}\n",
			env:      map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \" Off \"\n  }\n}\n",
			env:      map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"maybe\"\n  }\n}\n",
			env:      map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
		{
			settings: "{\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": 1\n  }\n}\n",
			env:      map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"},
		},
	} {
		h := newHome(t)
		write(t, h.settings, c.settings)

		h.setup(t, program)
		assert.Equal(t, c.env, variables(t, h.settings), c.settings)
		h.remove(t)

		assert.Equal(t, c.settings, read(t, h.settings), "nothing else moved") //nolint:testifylint // the bytes
	}
}

// recordedKeys returns the paths of the keys the record of Setup keeps the value before of.
func (h home) recordedKeys(t *testing.T) []string {
	t.Helper()
	var rec struct {
		Keys []struct {
			Path []string `json:"path"`
		} `json:"keys"`
	}
	require.NoError(t, json.Unmarshal([]byte(read(t, filepath.Join(h.folders.State, "claude-code.json"))), &rec))
	paths := make([]string, 0, len(rec.Keys))
	for _, key := range rec.Keys {
		paths = append(paths, strings.Join(key.Path, "."))
	}
	return paths
}

func TestAVariableThatTurnsTheMemoryOffAlreadyIsLeftAsItIs(t *testing.T) {
	for _, value := range []string{"1", "true", "TRUE", " yes ", "On"} {
		h := newHome(t)
		settings := "{\n  \"autoMemoryEnabled\": true,\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"" + value + "\"\n  }\n}\n"
		write(t, h.settings, settings)

		h.setup(t, program)
		again := h.setup(t, program)

		assert.Equal(t, map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": value}, variables(t, h.settings), value)
		assert.Equal(t, []string{"autoMemoryEnabled"}, h.recordedKeys(t), "nothing to put back for %q", value)
		assert.False(t, again.Changed(), value)
		h.remove(t)
		assert.Equal(t, settings, read(t, h.settings), value) //nolint:testifylint // the bytes: nothing else moved
	}
}

// asASetupWithoutTheVariable leaves the memory off as a setup that knew only autoMemoryEnabled
// left it, in the settings and in the record.
func (h home) asASetupWithoutTheVariable(t *testing.T) {
	t.Helper()
	const variable = ",\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"1\""
	settings := read(t, h.settings)
	require.Equal(t, 1, strings.Count(settings, variable))
	write(t, h.settings, strings.Replace(settings, variable, "", 1))
	path := filepath.Join(h.folders.State, "claude-code.json")
	var rec map[string]any
	require.NoError(t, json.Unmarshal([]byte(read(t, path)), &rec))
	keys := rec["keys"].([]any)
	rec["keys"] = slices.DeleteFunc(keys, func(key any) bool {
		return key.(map[string]any)["path"].([]any)[0] == "env"
	})
	require.Len(t, rec["keys"], len(keys)-1)
	data, err := json.Marshal(rec)
	require.NoError(t, err)
	write(t, path, string(data))
}

func TestSettingUpAgainTurnsOffTheMemoryAnOlderSetupLeftToTheEnvironment(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	h.setup(t, program)
	fresh := read(t, h.settings)
	h.asASetupWithoutTheVariable(t)

	change := h.setup(t, program)
	again := h.setup(t, program)

	assert.Equal(t, agent.Change{Files: []string{h.settings}}, change)
	assert.Equal(t, fresh, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
	assert.False(t, again.Changed())
	h.remove(t)
	assert.Equal(t, userSettings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
}

func TestSettingUpRefusesAnEnvThatIsNotAnObject(t *testing.T) {
	h := newHome(t)
	const settings = `{"env": ["CLAUDE_CODE_DISABLE_AUTO_MEMORY=1"]}`
	write(t, h.settings, settings)

	_, err := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.ErrorIs(t, err, agent.ErrInvalidSettings)
	assert.Equal(t, settings, read(t, h.settings)) //nolint:testifylint // the bytes: the file is left as it is
	_, err = os.Stat(h.folders.State)
	assert.ErrorIs(t, err, os.ErrNotExist, "nothing was recorded")
}

func TestWhatTheUserChangedSinceSetupIsTheirs(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	write(t, h.config, userConfig)
	h.setup(t, program)
	settings := strings.Replace(read(t, h.settings), `"autoMemoryEnabled": false`, `"autoMemoryEnabled": "later"`, 1)
	write(t, h.settings, strings.Replace(settings, `"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"`, `"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "0"`, 1))
	write(t, h.config, strings.Replace(read(t, h.config), program, "/opt/other/bin/server", 1))

	h.remove(t)

	assert.Contains(t, read(t, h.settings), `"autoMemoryEnabled": "later"`)
	assert.Equal(t, map[string]any{"LEVEL": 1.5, "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "0"}, variables(t, h.settings))
	assert.Contains(t, read(t, h.config), `"/opt/other/bin/server"`)
	assert.NotContains(t, read(t, h.settings), "hook session-start")
}

func TestAServerOfTheSameNameIsPutBack(t *testing.T) {
	h := newHome(t)
	const config = `{"mcpServers": {"remember": {"command": "notes-server"}}}`
	write(t, h.config, config)

	h.setup(t, program)
	assert.Contains(t, read(t, h.config), program)
	h.remove(t)

	assert.JSONEq(t, config, read(t, h.config))
}

func TestRemovingGivesBackTheSettings(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	h.setup(t, program)

	first := h.remove(t)
	second := h.remove(t)

	assert.Equal(t, agent.Change{Files: []string{h.settings, h.config}}, first)
	assert.False(t, second.Changed())
	assert.Equal(t, userSettings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
	assert.Empty(t, servers(t, h.config))
}

func TestAProgramWithSpacesIsQuoted(t *testing.T) {
	h := newHome(t)
	const spaced = "/Users/Jo O'Neil/go/bin/remember"

	h.setup(t, spaced)
	again := h.setup(t, spaced)

	assert.Contains(t, read(t, h.settings), `"command": "'/Users/Jo O'\\''Neil/go/bin/remember' hook action"`)
	assert.False(t, again.Changed())
	h.remove(t)
	_, err := os.Stat(h.settings)
	require.ErrorIs(t, err, os.ErrNotExist, "the settings setup made are gone")
}

func TestHooksOfAnotherProgramOfRememberAreReplaced(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": {
		"PreToolUse": [{"hooks": [{"type": "command", "command": "remember hook action"}]}],
		"PostToolBatch": [{"hooks": [
			{"type": "command", "command": "\"/old/bin/remember\" hook action", "timeout": 10},
			{"type": "command", "command": "/opt/remember/bin/remember hook action", "timeout": 10},
			{"type": "command", "command": "/opt/remember/bin/remember hook action", "timeout": 10}
		]}],
		"Stop": [{"hooks": [{"type": "command", "command": "remember hook turn-end && say done"}]}]
	}}`)

	h.setup(t, program)

	settings := read(t, h.settings)
	assert.NotContains(t, settings, "PreToolUse")
	assert.NotContains(t, settings, "/old/bin")
	assert.Equal(t, 1, strings.Count(settings, "hook action"))
	assert.Contains(t, settings, "remember hook turn-end && say done", "a command that does more is the user's")
}

// asAnOlderSetup writes the hooks of Remember in the settings as a setup before the hooks the
// agent does not wait for wrote them: one hook of a message, and the end of a session the agent
// waits for.
func (h home) asAnOlderSetup(t *testing.T) {
	t.Helper()
	settings := read(t, h.settings)
	for _, r := range [][2]string{
		{`},
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/remember/bin/remember hook user-message --async --watch",
            "timeout": 60,
            "async": true
          }
        ]
      }`, `}`},
		{`hook user-message --local"`, `hook user-message"`},
		{`hook session-end --async",
            "timeout": 10,
            "async": true`, `hook session-end",
            "timeout": 5`},
	} {
		require.Equal(t, 1, strings.Count(settings, r[0]), r[0])
		settings = strings.Replace(settings, r[0], r[1], 1)
	}
	write(t, h.settings, settings)
}

func TestSettingUpAgainUpgradesTheHooksOfAnOlderSetup(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	h.setup(t, program)
	fresh := read(t, h.settings)
	h.asAnOlderSetup(t)

	change := h.setup(t, program)

	assert.Equal(t, agent.Change{Files: []string{h.settings}}, change)
	assert.Equal(t, fresh, read(t, h.settings), "the hooks a setup writes afresh") //nolint:testifylint // the bytes: nothing else moved
}

func TestRemovingAfterAnUpgradeGivesBackTheSettings(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	h.setup(t, program)
	h.asAnOlderSetup(t)
	h.setup(t, program)

	h.remove(t)

	assert.Equal(t, userSettings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
}

func TestACommandOfRememberWithMoreThanItsFlagsIsTheUsers(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": {"UserPromptSubmit": [{"hooks": [
		{"type": "command", "command": "/opt/remember/bin/remember hook user-message --async now"},
		{"type": "command", "command": "/opt/remember/bin/remember hook action --agent=claude-code"}
	]}]}}`)

	h.setup(t, program)
	h.remove(t)

	assert.Contains(t, read(t, h.settings), "remember hook user-message --async now")
	assert.Contains(t, read(t, h.settings), "remember hook action --agent=claude-code")
}

func TestRemovingWithoutTheRecordRemovesWhatIsRemembers(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "say done"}]}]}}`)
	h.setup(t, program)
	require.NoError(t, os.RemoveAll(h.folders.State))

	change := h.remove(t)

	assert.Equal(t, agent.Change{
		Files: []string{h.settings, h.config},
		Left:  []string{"autoMemoryEnabled", "env.CLAUDE_CODE_DISABLE_AUTO_MEMORY"},
	}, change)
	assert.JSONEq(t, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "say done"}]}]}, "autoMemoryEnabled": false, `+
		`"env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}}`, read(t, h.settings))
	assert.Empty(t, servers(t, h.config))
}

func TestRemovingWithoutTheRecordNamesOnlyTheMemoryOffItLeaves(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	require.NoError(t, os.RemoveAll(h.folders.State))
	write(t, h.settings, strings.Replace(read(t, h.settings), `"autoMemoryEnabled": false`, `"autoMemoryEnabled": true`, 1))

	change := h.remove(t)

	assert.Equal(t, []string{"env.CLAUDE_CODE_DISABLE_AUTO_MEMORY"}, change.Left)
}

func TestRemovingWithoutTheRecordRefusesAnEnvThatIsNotAnObject(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	require.NoError(t, os.RemoveAll(h.folders.State))
	settings := strings.Replace(read(t, h.settings), `{
    "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"
  }`, `"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1"`, 1)
	write(t, h.settings, settings)

	_, err := h.agent.Remove(t.Context())

	require.ErrorIs(t, err, agent.ErrInvalidSettings)
	assert.Equal(t, settings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing moved
}

func TestRemovingWhereRememberIsNotNamesNoMemory(t *testing.T) {
	h := newHome(t)
	const settings = `{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}}`
	write(t, h.settings, settings)

	change := h.remove(t)

	assert.False(t, change.Changed())
	assert.Empty(t, change.Left, "the memory off is the user's")
	assert.Equal(t, settings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing moved
}

func TestRemovingForgetsWhatSetupChanged(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	entries, err := os.ReadDir(h.folders.State)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	info, err := entries[0].Info()
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	h.remove(t)

	entries, err = os.ReadDir(h.folders.State)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestTheHandlersOfTheUserInAGroupOfRememberStay(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, h.settings, strings.Replace(read(t, h.settings),
		`"command": "/opt/remember/bin/remember hook session-start",`,
		`"command": "/opt/remember/bin/remember hook session-start", "timeout": 10}, {"type": "command", "command": "date",`, 1))

	h.remove(t)

	assert.JSONEq(t, `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "date", "timeout": 10}]}]}}`, read(t, h.settings))
}

func TestHooksOfShapesRememberDoesNotKnowAreKept(t *testing.T) {
	h := newHome(t)
	const settings = `{"hooks": {"Stop": ["not a group", {"matcher": "x"}, {"hooks": "not a list"}, {"hooks": ["not a handler", {"type": "prompt"}]}]}}`
	write(t, h.settings, settings)

	h.setup(t, program)
	h.remove(t)

	assert.JSONEq(t, settings, read(t, h.settings))
}

func TestSettingsOfTheWrongShapeAreLeftAlone(t *testing.T) {
	for _, files := range []struct{ settings, config string }{
		{settings: `[]`},
		{settings: `{"a": }`},
		{settings: `{"hooks": []}`},
		{settings: `{"hooks": {"Stop": {}}}`},
		{settings: `{"hooks": {"SessionStart": {}}}`},
		{config: `{"mcpServers": []}`},
		{config: `"config"`},
	} {
		h := newHome(t)
		for file, content := range map[string]string{h.settings: files.settings, h.config: files.config} {
			if content != "" {
				write(t, file, content)
			}
		}

		_, setupErr := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})
		_, removeErr := h.agent.Remove(t.Context())

		require.ErrorIs(t, setupErr, agent.ErrInvalidSettings, files)
		require.ErrorIs(t, removeErr, agent.ErrInvalidSettings, files)
		for file, content := range map[string]string{h.settings: files.settings, h.config: files.config} {
			if content != "" {
				assert.Equal(t, content, read(t, file), files)
			}
		}
		_, err := os.Stat(h.folders.State)
		assert.ErrorIs(t, err, os.ErrNotExist, "nothing was recorded for %v", files)
	}
}

func TestAnEmptyFileIsEmptySettings(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, "\n")

	change := h.setup(t, program)

	assert.Contains(t, change.Files, h.settings)
	assert.Contains(t, read(t, h.settings), "hook session-start")
}

func TestTheIndentationOfTheFilesIsKept(t *testing.T) {
	h := newHome(t)
	const settings = "{\n\t\"model\": \"opus\",\n\t\"env\": {\n\t\t\"LEVEL\": \"1\"\n\t}\n}"
	write(t, h.settings, settings)

	h.setup(t, program)
	assert.Contains(t, read(t, h.settings), "\n\t\"hooks\": {\n\t\t\"SessionStart\": [")
	h.remove(t)

	assert.Equal(t, settings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
}

func TestASettingsFileOnOneLineIsWrittenOnSeveral(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"model":"opus"}`)

	h.setup(t, program)

	assert.True(t, strings.HasPrefix(read(t, h.settings), "{\n  \"model\": \"opus\",\n  \"hooks\": {"))
}

func TestTheModeOfTheFilesIsKept(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, "{}")
	require.NoError(t, os.Chmod(h.settings, 0o644))

	h.setup(t, program)

	info, err := os.Stat(h.settings)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

func TestALinkedFileIsWrittenWhereItLives(t *testing.T) {
	h := newHome(t)
	dotfiles := filepath.Join(t.TempDir(), "settings.json")
	write(t, dotfiles, "{}")
	require.NoError(t, os.MkdirAll(filepath.Dir(h.settings), 0o700))
	require.NoError(t, os.Symlink(dotfiles, h.settings))

	h.setup(t, program)

	info, err := os.Lstat(h.settings)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link was replaced")
	assert.Contains(t, read(t, dotfiles), "hook session-start")
}

func TestSettingsThatCannotBeReadFail(t *testing.T) {
	h := newHome(t)
	require.NoError(t, os.MkdirAll(h.settings, 0o700))

	_, setupErr := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})
	_, removeErr := h.agent.Remove(t.Context())

	require.Error(t, setupErr)
	require.Error(t, removeErr)
}

func TestAConfigurationThatCannotBeReadFails(t *testing.T) {
	h := newHome(t)
	require.NoError(t, os.MkdirAll(h.config, 0o700))

	_, err := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.Error(t, err)
}

func TestSettingsInAFolderThatIsAFileFail(t *testing.T) {
	h := newHome(t)
	write(t, filepath.Join(h.folders.Home, ".claude"), "")

	_, err := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.Error(t, err)
}

func TestSettingsThatCannotBeWrittenFail(t *testing.T) {
	h := newHome(t)
	require.NoError(t, os.Chmod(h.folders.Home, 0o500))
	t.Cleanup(func() { _ = os.Chmod(h.folders.Home, 0o700) })

	_, err := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.Error(t, err)
}

func TestSettingUpWithoutAFolderForItsRecordFails(t *testing.T) {
	folders := agent.Folders{Home: t.TempDir()}

	_, err := newHome(t).with(folders).Setup(t.Context(), agent.SetupOptions{Program: program})

	require.ErrorIs(t, err, agent.ErrNoState)
	entries, readErr := os.ReadDir(folders.Home)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "nothing was written without a record")
}

func TestRemovingWithoutAFolderForItsRecordRemovesWhatIsRemembers(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)

	_, err := h.with(agent.Folders{Home: h.folders.Home}).Remove(t.Context())

	require.NoError(t, err)
	assert.NotContains(t, read(t, h.settings), "hook")
}

func TestARecordThatCannotBeReadFails(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	write(t, filepath.Join(h.folders.State, "claude-code.json"), "{ not a record")

	_, setupErr := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})
	_, removeErr := h.agent.Remove(t.Context())

	require.Error(t, setupErr)
	require.Error(t, removeErr)
}

func TestARecordInAFolderThatIsAFileFails(t *testing.T) {
	h := newHome(t)
	write(t, h.folders.State, "")

	_, setupErr := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})
	_, removeErr := h.agent.Remove(t.Context())

	require.Error(t, setupErr)
	require.Error(t, removeErr)
}

func TestSettingUpFollowsTheFolderTheUserMovedTheSettingsTo(t *testing.T) {
	h := newHome(t)
	moved := filepath.Join(t.TempDir(), "claude")
	folders := agent.Folders{Home: h.folders.Home, Config: moved, State: h.folders.State}
	settings, config := filepath.Join(moved, "settings.json"), filepath.Join(moved, ".claude.json")
	write(t, settings, userSettings)

	change, err := h.with(folders).Setup(t.Context(), agent.SetupOptions{Program: program})

	require.NoError(t, err)
	assert.Equal(t, agent.Change{Files: []string{settings, config}}, change)
	assert.Contains(t, read(t, settings), "hook session-start")
	assert.Equal(t, map[string]any{"remember": rememberServer}, servers(t, config))
	entries, err := os.ReadDir(h.folders.Home)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing was written in ~/.claude")
}

func TestEachFolderOfSettingsHasItsOwnRecord(t *testing.T) {
	h := newHome(t)
	moved := filepath.Join(t.TempDir(), "claude")
	other := h.with(agent.Folders{Home: h.folders.Home, Config: moved, State: h.folders.State})
	write(t, h.settings, userSettings)
	write(t, filepath.Join(moved, "settings.json"), userSettings)
	h.setup(t, program)
	_, err := other.Setup(t.Context(), agent.SetupOptions{Program: program})
	require.NoError(t, err)

	_, err = other.Remove(t.Context())
	require.NoError(t, err)

	assert.Equal(t, userSettings, read(t, filepath.Join(moved, "settings.json"))) //nolint:testifylint // the bytes: nothing else moved
	assert.Contains(t, read(t, h.settings), "hook session-start", "the settings of ~/.claude keep Remember")
	h.remove(t)
	assert.Equal(t, userSettings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
}
