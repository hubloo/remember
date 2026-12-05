package machine_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
	"github.com/hubloo/remember/internal/agent/mocks"
	"github.com/hubloo/remember/pkg/kit/cli"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

// claudeFiles are the files of the settings of Claude Code in the home folder of the user.
func claudeFiles(t *testing.T) (settings, config string) {
	t.Helper()
	user, err := os.UserHomeDir()
	require.NoError(t, err)
	return filepath.Join(user, ".claude", "settings.json"), filepath.Join(user, ".claude.json")
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var v map[string]any
	require.NoError(t, json.Unmarshal(data, &v))
	return v
}

func TestSetupPlugsRememberIntoTheAgentWithThisProgram(t *testing.T) {
	home := homes(t)
	settings, config := claudeFiles(t)

	r := run(t, []string{"setup", "claude-code"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "Remember is plugged into claude-code: its hooks and its tools run "+program+", and the memory of claude-code is off.\n"+
		"Changed "+settings+" and "+config+".\n"+
		"Restart the sessions of claude-code that run for them to see it.\n", r.out)
	assert.Equal(t, false, readJSON(t, settings)["autoMemoryEnabled"])
	assert.Equal(t, map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}, readJSON(t, settings)["env"])
	server := readJSON(t, config)["mcpServers"].(map[string]any)["remember"].(map[string]any)
	assert.Equal(t, program, server["command"])
	assert.Equal(t, []any{"mcp"}, server["args"])
	assert.FileExists(t, filepath.Join(home.Agents(), "claude-code.json"), "the record of what setup changed")
	info, err := os.Stat(home.Dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())
}

func TestSetupAgainChangesNothing(t *testing.T) {
	homes(t)
	require.Equal(t, 0, run(t, []string{"setup", "claude-code"}).code)

	r := run(t, []string{"setup", "claude-code"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "Remember is already plugged into claude-code, with "+program+": nothing changed.\n", r.out)
}

func TestSetupRemovePutsBackWhatSetupChanged(t *testing.T) {
	homes(t)
	settings, config := claudeFiles(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(settings), 0o700))
	before := "{\n  \"autoMemoryEnabled\": true,\n  \"theme\": \"dark\",\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"0\"\n  }\n}\n"
	require.NoError(t, os.WriteFile(settings, []byte(before), 0o600))
	require.Equal(t, 0, run(t, []string{"setup", "claude-code"}).code)
	require.Equal(t, map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}, readJSON(t, settings)["env"])

	r := run(t, []string{"setup", "claude-code", "--remove"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "Remember is unplugged from claude-code: its hooks and its tools are gone, and the memory of claude-code is as it was.\n"+
		"Changed "+settings+" and "+config+".\n"+
		"Restart the sessions of claude-code that run for them to see it.\n", r.out)
	after, err := os.ReadFile(settings)
	require.NoError(t, err)
	assert.Equal(t, before, string(after))
}

func TestSetupRemoveWithoutTheRecordSaysWhatItLeavesOfTheMemory(t *testing.T) {
	home := homes(t)
	settings, config := claudeFiles(t)
	require.Equal(t, 0, run(t, []string{"setup", "claude-code"}).code)
	require.NoError(t, os.Remove(filepath.Join(home.Agents(), "claude-code.json")))

	r := run(t, []string{"setup", "claude-code", "--remove"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "Remember is unplugged from claude-code: its hooks and its tools are gone, but nothing says what the memory "+
		"of claude-code was before setup, and what setup set to turn it off stays: autoMemoryEnabled, env.CLAUDE_CODE_DISABLE_AUTO_MEMORY.\n"+
		"Changed "+settings+" and "+config+".\n"+
		"Restart the sessions of claude-code that run for them to see it.\n", r.out)
	assert.Equal(t, map[string]any{"autoMemoryEnabled": false, "env": map[string]any{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}},
		readJSON(t, settings))
}

func TestSetupRemoveSaysWhenThereIsNothingToRemove(t *testing.T) {
	homes(t)

	r := run(t, []string{"setup", "claude-code", "--remove"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "Remember is not plugged into claude-code: nothing changed.\n", r.out)
}

func TestSetupRefusesAnAgentItDoesNotKnow(t *testing.T) {
	home := homes(t)

	r := run(t, []string{"setup", "codex"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "UNKNOWN_AGENT")
	assert.Contains(t, r.errOut, "claude-code")
	assert.NoDirExists(t, home.Dir, "nothing is made for an agent refused")
}

func TestSetupLeavesSettingsTheAgentWouldNotWrite(t *testing.T) {
	homes(t)
	settings, _ := claudeFiles(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(settings), 0o700))
	require.NoError(t, os.WriteFile(settings, []byte("not json"), 0o600))

	for _, args := range [][]string{{"setup", "claude-code"}, {"setup", "claude-code", "--remove"}} {
		r := run(t, args)

		assert.Equal(t, cli.ExitMachine, r.code, args)
		assert.Contains(t, r.errOut, "INVALID_SETTINGS", args)
		data, err := os.ReadFile(settings)
		require.NoError(t, err)
		assert.Equal(t, "not json", string(data), args)
	}
}

func TestSetupFailsWithTheAgent(t *testing.T) {
	homes(t)
	a := mocks.NewAgent(t)
	a.EXPECT().Name().Return("fake")
	a.EXPECT().Setup(mock.Anything, mock.Anything).Return(agent.Change{}, errors.New("disk full"))
	a.EXPECT().Remove(mock.Anything).Return(agent.Change{}, errors.New("disk full"))
	fake := func(agent.Folders) agent.Agent { return a }

	setup := run(t, []string{"setup", "fake"}, fake)
	remove := run(t, []string{"setup", "fake", "--remove"}, fake)

	assert.Equal(t, cli.ExitFailed, setup.code)
	assert.Equal(t, "remember: plug remember into fake: disk full\n", setup.errOut)
	assert.Equal(t, cli.ExitFailed, remove.code)
	assert.Equal(t, "remember: unplug remember from fake: disk full\n", remove.errOut)
}

func TestSetupNeedsTheHomeFolders(t *testing.T) {
	homes(t)
	t.Setenv("REMEMBER_HOME", "relative")

	wrongHome := run(t, []string{"setup", "claude-code"})

	assert.Equal(t, cli.ExitMachine, wrongHome.code)
	assert.Contains(t, wrongHome.errOut, "INVALID_HOME")

	homes(t)
	t.Setenv("HOME", "")

	noUser := run(t, []string{"setup", "claude-code"})

	assert.Equal(t, cli.ExitMachine, noUser.code)
	assert.Contains(t, noUser.errOut, "find the home folder")
}

func TestSetupReportsAWriterThatFails(t *testing.T) {
	homes(t)
	for _, c := range []struct {
		args   []string
		writes int
	}{
		{[]string{"setup", "claude-code"}, 0},
		{[]string{"setup", "claude-code", "--remove"}, 1},
		{[]string{"setup", "claude-code"}, 1},
		{[]string{"setup", "claude-code"}, 0},
		{[]string{"setup", "claude-code", "--remove"}, 0},
		{[]string{"setup", "claude-code", "--remove"}, 0},
	} {
		code := execute(t, c.args, &failAfter{n: c.writes})

		assert.Equal(t, cli.ExitFailed, code, c.args)
	}
}

func TestSetupChangesTheSettingsOfClaudeCodeWhereTheUserMovedThem(t *testing.T) {
	homes(t)
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	settings, config := filepath.Join(moved, "settings.json"), filepath.Join(moved, ".claude.json")

	r := run(t, []string{"setup", "claude-code"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, "Changed "+settings+" and "+config+".\n")
	assert.Equal(t, false, readJSON(t, settings)["autoMemoryEnabled"])
	home, _ := claudeFiles(t)
	assert.NoFileExists(t, home, "the settings in the home folder are not those Claude Code reads")
}

func TestSetupRefusesAFolderOfClaudeCodeThatIsNotAbsolute(t *testing.T) {
	home := homes(t)
	t.Setenv("CLAUDE_CONFIG_DIR", ".claude-work")

	r := run(t, []string{"setup", "claude-code"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "INVALID_AGENT_FOLDER")
	assert.NoDirExists(t, home.Dir)
}

func TestSetupNeedsAClaudeCodeItCanPlugInto(t *testing.T) {
	for want, claude := range map[string]agent.New{
		"AGENT_TOO_OLD": claudeCode(t, "2.1.100"),
		"AGENT_NOT_FOUND": func(folders agent.Folders) agent.Agent {
			return claudecode.NewWith(folders, claudecode.Options{Binary: filepath.Join(t.TempDir(), "claude")})
		},
	} {
		homes(t)
		settings, _ := claudeFiles(t)

		r := run(t, []string{"setup", "claude-code"}, claude)

		assert.Equal(t, cli.ExitMachine, r.code, want)
		assert.Contains(t, r.errOut, "remember: plug remember into claude-code: "+want, want)
		assert.NoFileExists(t, settings, want)
	}
}

func TestSetupPlugsInTheProgramAtItsCleanPath(t *testing.T) {
	homes(t)
	_, config := claudeFiles(t)
	d := deps(t)
	d.Executable = func() (string, error) { return "/opt/remember/bin/../bin//remember", nil }

	r := runDeps(t, nil, []string{"setup", "claude-code"}, d)

	require.Equal(t, 0, r.code, r.errOut)
	server := readJSON(t, config)["mcpServers"].(map[string]any)["remember"].(map[string]any)
	assert.Equal(t, program, server["command"])
}

func TestSetupRefusesAProgramGoRunBuilt(t *testing.T) {
	homes(t)
	settings, _ := claudeFiles(t)
	built := filepath.Join(kitconfig.TempDir(), "go-build1234", "b001", "exe", "remember")
	d := deps(t)
	d.Executable = func() (string, error) { return built, nil }

	r := runDeps(t, nil, []string{"setup", "claude-code"}, d)

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: "+built+" is in the folder of temporary files, where `go run` builds a program that goes away "+
		"with it: install remember with `go install github.com/hubloo/remember@latest`, then run its setup\n", r.errOut)
	assert.NoFileExists(t, settings)
}

func TestSetupSaysWhenItCannotFindTheProgram(t *testing.T) {
	homes(t)
	d := deps(t)
	d.Executable = func() (string, error) { return "", errors.New("no such program") }

	r := runDeps(t, nil, []string{"setup", "claude-code"}, d)

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Equal(t, "remember: find the remember that runs: no such program\n", r.errOut)
}
