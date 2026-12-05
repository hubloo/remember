package claudecode_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

// serverJSON is the MCP server of Remember of program, as Setup gives it to claude.
const serverJSON = `{"type":"stdio","command":"/opt/remember/bin/remember","args":["mcp"],"env":{}}`

func TestTheServerIsRegisteredThroughClaude(t *testing.T) {
	h := newHome(t)

	h.setup(t, program)
	again := h.setup(t, program)
	h.remove(t)

	assert.False(t, again.Changed())
	assert.Equal(t, []string{
		"--version",
		"mcp add-json --scope user remember " + serverJSON,
		"--version",
		"mcp remove --scope user remember",
	}, h.claude.calls(t))
}

func TestClaudeRunsInTheFoldersOfTheAgent(t *testing.T) {
	h := newHome(t)
	moved := filepath.Join(t.TempDir(), "claude")
	folders := agent.Folders{Home: h.folders.Home, Config: moved, State: h.folders.State}
	a := claudecode.NewWith(folders, claudecode.Options{Binary: h.claude.path})

	_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program})
	require.NoError(t, err)

	assert.Equal(t, map[string]any{"remember": rememberServer}, servers(t, filepath.Join(moved, ".claude.json")))
	_, err = os.Stat(h.config)
	require.ErrorIs(t, err, os.ErrNotExist, "claude found the folder of the settings")
	_, err = a.Remove(t.Context())
	require.NoError(t, err)
	assert.Empty(t, servers(t, filepath.Join(moved, ".claude.json")))
}

func TestSettingUpWithoutClaudeFails(t *testing.T) {
	h := newHome(t)
	missing := claudecode.NewWith(h.folders, claudecode.Options{Binary: filepath.Join(t.TempDir(), "claude")})

	_, err := missing.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.ErrorIs(t, err, agent.ErrAgentNotFound)
	assert.Contains(t, err.Error(), "2.1.118")
	entries, readErr := os.ReadDir(h.folders.Home)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "nothing was written")
}

func TestTheVersionOfClaudeCodeIsChecked(t *testing.T) {
	for version, want := range map[string]error{
		"2.1.118":        nil,
		"2.1.200-beta.1": nil,
		"2.2.0":          nil,
		"3.0.0":          nil,
		"2.1.117":        agent.ErrAgentTooOld,
		"1.9.999":        agent.ErrAgentTooOld,
	} {
		h := newHome(t)
		h.claude = newClaude(t, version)

		_, err := h.with(h.folders).Setup(t.Context(), agent.SetupOptions{Program: program})

		if want == nil {
			require.NoError(t, err, version)
			continue
		}
		require.ErrorIs(t, err, want, version)
		assert.Contains(t, err.Error(), "needs 2.1.118 or later", version)
		_, statErr := os.Stat(h.folders.State)
		require.ErrorIs(t, statErr, os.ErrNotExist, "nothing was recorded for %s", version)
	}
}

func TestAVersionThatCannotBeReadFails(t *testing.T) {
	h := newHome(t)
	h.claude = newClaude(t, "nightly")

	_, err := h.with(h.folders).Setup(t.Context(), agent.SetupOptions{Program: program})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "nightly")
}

func TestAClaudeThatFailsFailsWithoutTheServer(t *testing.T) {
	h := newHome(t)
	h.claude.fail(t, "mcp add-json")

	_, err := h.agent.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "claude mcp add-json")
	assert.Contains(t, err.Error(), "the configuration is locked")
	assert.NotContains(t, err.Error(), program, "the server is left out of the error")
}

func TestRemovingWithoutClaudeFailsWhileTheServerIsThere(t *testing.T) {
	h := newHome(t)
	h.setup(t, program)
	installed := read(t, h.settings)
	missing := claudecode.NewWith(h.folders, claudecode.Options{Binary: filepath.Join(t.TempDir(), "claude")})

	_, err := missing.Remove(t.Context())

	require.ErrorIs(t, err, agent.ErrAgentNotFound)
	assert.Equal(t, installed, read(t, h.settings), "nothing was removed") //nolint:testifylint // the bytes
}

func TestRemovingWithoutClaudeRemovesTheHooksWithoutAServer(t *testing.T) {
	h := newHome(t)
	write(t, h.settings, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "/opt/remember/bin/remember hook turn-end"}]}]}}`)
	missing := claudecode.NewWith(h.folders, claudecode.Options{Binary: filepath.Join(t.TempDir(), "claude")})

	change, err := missing.Remove(t.Context())

	require.NoError(t, err)
	assert.Equal(t, agent.Change{Files: []string{h.settings}}, change)
}

func TestClaudeIsFoundWhereItsInstallersPutItOffThePath(t *testing.T) {
	h := newHome(t)
	t.Setenv("PATH", t.TempDir())
	bin := filepath.Join(h.folders.Home, ".local", "bin")
	installed := claude{path: filepath.Join(bin, "claude"), dir: bin}
	require.NoError(t, os.MkdirAll(bin, 0o700))
	require.NoError(t, os.Symlink(executable, installed.path))
	write(t, filepath.Join(bin, "version"), "2.1.340")
	var ran []string
	a := claudecode.NewStarting(h.folders, "", func(cmd *exec.Cmd) error {
		ran = append(ran, cmd.Path)
		if code := installed.run(cmd.Env, cmd.Args[1:], cmd.Stdout, cmd.Stderr); code != 0 {
			return fmt.Errorf("exit status %d", code)
		}
		return nil
	})

	_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.NoError(t, err)
	assert.Equal(t, []string{installed.path, installed.path}, ran)
}

func TestClaudeRunsOutOfTheSessionThatRunsSetup(t *testing.T) {
	h := newHome(t)
	var environ []string
	a := claudecode.NewStarting(h.folders, h.claude.path, func(cmd *exec.Cmd) error {
		environ = cmd.Env
		return h.claude.agentRun(cmd)
	})
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), "elsewhere"))

	_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program})

	require.NoError(t, err)
	assert.NotContains(t, environ, "CLAUDECODE=1")
	assert.Contains(t, environ, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	assert.Contains(t, environ, "HOME="+h.folders.Home)
	for _, kv := range environ {
		assert.NotContains(t, kv, "CLAUDE_CONFIG_DIR=", "the folder of the settings is the agent's")
	}
}
