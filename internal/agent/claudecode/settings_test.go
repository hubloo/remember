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

// home is the home folder of a test and its settings.
type home struct {
	agent    agent.Agent
	folders  agent.Folders
	settings string
}

func newHome(t *testing.T) home {
	t.Helper()
	folders := agent.Folders{Home: t.TempDir()}
	return home{
		agent:    claudecode.New(folders),
		folders:  folders,
		settings: filepath.Join(folders.Home, ".claude", "settings.json"),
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

func TestSettingUpInstallsTheHooks(t *testing.T) {
	h := newHome(t)

	change := h.setup(t, program)

	assert.Equal(t, agent.Change{Files: []string{h.settings}}, change)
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
  }
}
`, read(t, h.settings))
}

func TestSettingUpKeepsEverythingElse(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)

	h.setup(t, program)

	settings := read(t, h.settings)
	assert.True(t, strings.HasPrefix(settings, "{\n  \"model\": \"opus\",\n  \"autoMemoryEnabled\": true,\n  \"permissions\": {"), settings)
	assert.Contains(t, settings, `"command": "check-edit && echo <ok>"`)
	assert.Contains(t, settings, `"LEVEL": 1.50`)
	assert.Less(t, strings.Index(settings, `"say done"`), strings.Index(settings, `hook turn-end`), "the hook of the user runs first")
	assert.Less(t, strings.Index(settings, `"PreToolUse"`), strings.Index(settings, `"SessionStart"`))
}

func TestRemovingGivesBackTheSettings(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, userSettings)
	h.setup(t, program)

	first := h.remove(t)
	second := h.remove(t)

	assert.Equal(t, agent.Change{Files: []string{h.settings}}, first)
	assert.False(t, second.Changed())
	assert.Equal(t, userSettings, read(t, h.settings)) //nolint:testifylint // the bytes: nothing else moved
}

func TestAProgramWithSpacesIsQuoted(t *testing.T) {
	h := newHome(t)
	const spaced = "/Users/Jo O'Neil/go/bin/remember"

	h.setup(t, spaced)
	again := h.setup(t, spaced)

	assert.Contains(t, read(t, h.settings), `"command": "'/Users/Jo O'\\''Neil/go/bin/remember' hook action"`)
	assert.False(t, again.Changed())
	h.remove(t)
	assert.JSONEq(t, "{}", read(t, h.settings))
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
	for _, settings := range []string{`[]`, `{"a": }`, `{"hooks": []}`, `{"hooks": {"Stop": {}}}`, `{"hooks": {"SessionStart": {}}}`} {
		h := newHome(t)
		write(t, h.settings, settings)

		_, setupErr := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})
		_, removeErr := h.agent.Remove(t.Context())

		require.ErrorIs(t, setupErr, agent.ErrInvalidSettings, settings)
		require.ErrorIs(t, removeErr, agent.ErrInvalidSettings, settings)
		assert.Equal(t, settings, read(t, h.settings))
	}
}

func TestAnEmptyFileIsEmptySettings(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, "\n")

	change := h.setup(t, program)

	assert.Contains(t, change.Files, h.settings)
	assert.Contains(t, read(t, h.settings), "hook session-start")
}

func TestTheIndentationOfTheSettingsIsKept(t *testing.T) {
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

func TestTheModeOfTheSettingsIsKept(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, "{}")
	require.NoError(t, os.Chmod(h.settings, 0o644))

	h.setup(t, program)

	info, err := os.Stat(h.settings)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

func TestLinkedSettingsAreWrittenWhereTheyLive(t *testing.T) {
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
