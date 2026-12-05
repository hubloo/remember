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

// home is the home folder of a test and its files.
type home struct {
	agent            agent.Agent
	folders          agent.Folders
	settings, config string
}

func newHome(t *testing.T) home {
	t.Helper()
	folders := agent.Folders{Home: t.TempDir(), State: filepath.Join(t.TempDir(), "client")}
	return home{
		agent:    claudecode.New(folders),
		folders:  folders,
		settings: filepath.Join(folders.Home, ".claude", "settings.json"),
		config:   filepath.Join(folders.Home, ".claude.json"),
	}
}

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
            "command": "/opt/remember/bin/remember hook user-message",
            "timeout": 10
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
            "command": "/opt/remember/bin/remember hook session-end",
            "timeout": 5
          }
        ]
      }
    ]
  },
  "autoMemoryEnabled": false
}
`, read(t, h.settings))
	//nolint:testifylint // the bytes: the file is written as Claude Code writes it
	assert.Equal(t, `{
  "mcpServers": {
    "remember": {
      "type": "stdio",
      "command": "/opt/remember/bin/remember",
      "args": [
        "mcp"
      ],
      "env": {}
    }
  }
}
`, read(t, h.config))
}

func TestSettingUpKeepsEverythingElse(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	write(t, h.config, userConfig)

	h.setup(t, program)

	settings := read(t, h.settings)
	assert.True(t, strings.HasPrefix(settings, "{\n  \"model\": \"opus\",\n  \"autoMemoryEnabled\": false,\n  \"permissions\": {"), settings)
	assert.Contains(t, settings, `"command": "check-edit && echo <ok>"`)
	assert.Contains(t, settings, `"LEVEL": 1.50`)
	assert.Less(t, strings.Index(settings, `"say done"`), strings.Index(settings, `hook turn-end`), "the hook of the user runs first")
	assert.Less(t, strings.Index(settings, `"PreToolUse"`), strings.Index(settings, `"SessionStart"`))
	config := read(t, h.config)
	assert.True(t, strings.HasPrefix(config, "{\n  \"numStartups\": 42,\n  \"autoUpdates\": false,\n  \"mcpServers\": {\n    \"garden-docs\": {"), config)
	assert.Less(t, strings.Index(config, `"garden-docs"`), strings.Index(config, `"remember"`))
	assert.True(t, strings.HasSuffix(config, "\n    }\n  }\n}"), "the file still ends without a newline")
}

func TestTheMemoryAlreadyOffStaysOff(t *testing.T) {
	h := newHome(t)
	const settings = "{\n  \"autoMemoryEnabled\": false\n}\n"
	write(t, h.settings, settings)

	h.setup(t, program)
	h.remove(t)

	assert.Equal(t, settings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
}

func TestWhatTheUserChangedSinceSetupIsTheirs(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	write(t, h.config, userConfig)
	h.setup(t, program)
	write(t, h.settings, strings.Replace(read(t, h.settings), `"autoMemoryEnabled": false`, `"autoMemoryEnabled": "later"`, 1))
	write(t, h.config, strings.Replace(read(t, h.config), program, "/opt/other/bin/server", 1))

	h.remove(t)

	assert.Contains(t, read(t, h.settings), `"autoMemoryEnabled": "later"`)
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
	_, err := os.Stat(h.config)
	require.ErrorIs(t, err, os.ErrNotExist, "the configuration setup made is gone")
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

func TestRemovingWithoutTheRecordRemovesWhatIsRemembers(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "say done"}]}]}}`)
	h.setup(t, program)
	require.NoError(t, os.RemoveAll(h.folders.State))

	change := h.remove(t)

	assert.Equal(t, agent.Change{Files: []string{h.settings, h.config}}, change)
	assert.JSONEq(t, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "say done"}]}]}, "autoMemoryEnabled": false}`, read(t, h.settings))
	assert.JSONEq(t, `{}`, read(t, h.config))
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
	const config = "{\n    \"numStartups\": 3\n}\n"
	write(t, h.config, config)

	h.setup(t, program)
	assert.Contains(t, read(t, h.settings), "\n\t\"hooks\": {\n\t\t\"SessionStart\": [")
	assert.Contains(t, read(t, h.config), "\n    \"mcpServers\": {\n        \"remember\": {")
	h.remove(t)

	assert.Equal(t, settings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
	assert.Equal(t, config, read(t, h.config))     //nolint:testifylint // the bytes: nothing else moved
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

func TestLinkedFilesAreWrittenWhereTheyLive(t *testing.T) {
	h := newHome(t)
	dotfiles := t.TempDir()
	for file, target := range map[string]string{h.settings: "settings.json", h.config: "claude.json"} {
		write(t, filepath.Join(dotfiles, target), "{}")
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
		require.NoError(t, os.Symlink(filepath.Join(dotfiles, target), file))
	}

	h.setup(t, program)

	for _, file := range []string{h.settings, h.config} {
		info, err := os.Lstat(file)
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link %s was replaced", file)
	}
	assert.Contains(t, read(t, filepath.Join(dotfiles, "settings.json")), "hook session-start")
	assert.Contains(t, read(t, filepath.Join(dotfiles, "claude.json")), `"remember"`)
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

	_, err := claudecode.New(folders).Setup(t.Context(), agent.SetupOptions{Program: program})

	require.ErrorIs(t, err, agent.ErrNoState)
	entries, readErr := os.ReadDir(folders.Home)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "nothing was written without a record")
}

func TestRemovingWithoutAFolderForItsRecordRemovesWhatIsRemembers(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)

	_, err := claudecode.New(agent.Folders{Home: h.folders.Home}).Remove(t.Context())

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

	change, err := claudecode.New(folders).Setup(t.Context(), agent.SetupOptions{Program: program})

	require.NoError(t, err)
	assert.Equal(t, agent.Change{Files: []string{settings, config}}, change)
	assert.Contains(t, read(t, settings), "hook session-start")
	assert.Contains(t, read(t, config), `"remember"`)
	entries, err := os.ReadDir(h.folders.Home)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing was written in ~/.claude")
}

func TestEachFolderOfSettingsHasItsOwnRecord(t *testing.T) {
	h := newHome(t)
	moved := filepath.Join(t.TempDir(), "claude")
	other := claudecode.New(agent.Folders{Home: h.folders.Home, Config: moved, State: h.folders.State})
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
