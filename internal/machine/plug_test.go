package machine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/mocks"
	"github.com/hubloo/remember/pkg/kit/cli"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

// hostPlug is what plug prints for a host.
type hostPlug struct {
	Present    bool                       `json:"present"`
	Hooks      json.RawMessage            `json:"hooks"`
	MCPServers map[string]json.RawMessage `json:"mcp_servers"`
	Env        map[string]string          `json:"env"`
	Minimum    string                     `json:"min_claude_code"`
}

// plugged runs plug --json for Claude Code and reads what it prints.
func plugged(t *testing.T) hostPlug {
	t.Helper()
	r := run(t, []string{"plug", "claude-code", "--json"})
	require.Equal(t, 0, r.code, r.errOut)
	var p hostPlug
	require.NoError(t, json.Unmarshal([]byte(r.out), &p))
	return p
}

// pluggedJSON is what plug --json prints for program in settings that do not run Remember: the
// contract of a host.
const pluggedJSON = `{"present":false,"hooks":{` +
	`"SessionStart":[{"hooks":[{"type":"command","command":"/opt/remember/bin/remember hook session-start","timeout":10}]}],` +
	`"UserPromptSubmit":[{"hooks":[{"type":"command","command":"/opt/remember/bin/remember hook user-message --local","timeout":10}]},` +
	`{"hooks":[{"type":"command","command":"/opt/remember/bin/remember hook user-message --async --watch","timeout":60,"async":true}]}],` +
	`"PostToolBatch":[{"hooks":[{"type":"command","command":"/opt/remember/bin/remember hook action","timeout":10}]}],` +
	`"Stop":[{"hooks":[{"type":"command","command":"/opt/remember/bin/remember hook turn-end","timeout":30}]}],` +
	`"StopFailure":[{"hooks":[{"type":"command","command":"/opt/remember/bin/remember hook turn-end","timeout":30}]}],` +
	`"SessionEnd":[{"hooks":[{"type":"command","command":"/opt/remember/bin/remember hook session-end --async","timeout":10,"async":true}]}]},` +
	`"mcp_servers":{"remember":{"type":"stdio","command":"/opt/remember/bin/remember","args":["mcp"],"env":{}}},` +
	`"env":{"CLAUDE_CODE_DISABLE_AUTO_MEMORY":"1"},"min_claude_code":"2.1.118"}`

func TestPlugPrintsWhatAHostGivesASessionOnOneLine(t *testing.T) {
	home := homes(t)

	r := run(t, []string{"plug", "claude-code", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, pluggedJSON+"\n", r.out) //nolint:testifylint // the bytes: one line, the keys in their order
	assert.Empty(t, r.errOut)
	assert.NotContains(t, r.out, home.Dir, "the host gives the home in the environment")
}

func TestPlugPrintsItIndentedForAPerson(t *testing.T) {
	homes(t)
	var want bytes.Buffer
	require.NoError(t, json.Indent(&want, []byte(pluggedJSON), "", "  "))

	r := run(t, []string{"plug", "claude-code"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, want.String()+"\n", r.out)
}

func TestPlugGivesTheHooksAndTheServerSetupInstalls(t *testing.T) {
	homes(t)
	settings, config := claudeFiles(t)
	before := plugged(t)
	require.Equal(t, 0, run(t, []string{"setup", "claude-code"}).code)

	after := plugged(t)

	var written struct {
		Hooks json.RawMessage   `json:"hooks"`
		Env   map[string]string `json:"env"`
	}
	data, err := os.ReadFile(settings)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &written))
	registered, err := json.Marshal(readJSON(t, config)["mcpServers"].(map[string]any)["remember"])
	require.NoError(t, err)
	assert.JSONEq(t, string(written.Hooks), string(before.Hooks), "the hooks setup writes")
	assert.JSONEq(t, string(registered), string(before.MCPServers["remember"]), "the MCP server setup registers")
	assert.Len(t, before.MCPServers, 1)
	assert.Equal(t, written.Env, before.Env, "the variable setup writes")
	assert.Equal(t, "2.1.118", before.Minimum, "the oldest Claude Code setup installs Remember in")
	assert.False(t, before.Present)
	assert.True(t, after.Present, "the settings of the user run Remember: the host adds no hook and no server")
	assert.Equal(t, before.Hooks, after.Hooks)
}

func TestPlugWritesNothing(t *testing.T) {
	home := homes(t)
	user, err := os.UserHomeDir()
	require.NoError(t, err)

	r := run(t, []string{"plug", "claude-code", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.NoDirExists(t, home.Dir)
	entries, err := os.ReadDir(user)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestPlugReadsTheSettingsOfClaudeCodeWhereTheUserMovedThem(t *testing.T) {
	homes(t)
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	require.Equal(t, 0, run(t, []string{"setup", "claude-code"}).code)

	there := plugged(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home := plugged(t)

	assert.True(t, there.Present)
	assert.False(t, home.Present, "the settings in the home folder do not run Remember")
}

func TestPlugRefusesAnAgentItDoesNotKnow(t *testing.T) {
	homes(t)

	r := run(t, []string{"plug", "codex", "--json"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "UNKNOWN_AGENT")
	assert.Contains(t, r.errOut, "claude-code")
	assert.Empty(t, r.out)
}

func TestPlugFailsOnSettingsTheAgentWouldNotWrite(t *testing.T) {
	homes(t)
	settings, _ := claudeFiles(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(settings), 0o700))
	require.NoError(t, os.WriteFile(settings, []byte("not json"), 0o600))

	r := run(t, []string{"plug", "claude-code", "--json"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "remember: read the settings of claude-code: INVALID_SETTINGS")
	assert.Empty(t, r.out)
}

func TestPlugFailsWithTheAgent(t *testing.T) {
	homes(t)
	a := mocks.NewAgent(t)
	a.EXPECT().Name().Return("fake")
	a.EXPECT().Plug(mock.Anything, agent.PlugOptions{Program: program}).Return(agent.Plug{}, errors.New("disk full"))

	r := run(t, []string{"plug", "fake", "--json"}, func(agent.Folders) agent.Agent { return a })

	assert.Equal(t, cli.ExitFailed, r.code)
	assert.Equal(t, "remember: read the settings of fake: disk full\n", r.errOut)
}

func TestPlugNeedsTheHomeFolders(t *testing.T) {
	homes(t)
	t.Setenv("REMEMBER_HOME", "relative")

	wrongHome := run(t, []string{"plug", "claude-code", "--json"})

	assert.Equal(t, cli.ExitMachine, wrongHome.code)
	assert.Contains(t, wrongHome.errOut, "INVALID_HOME")

	homes(t)
	t.Setenv("HOME", "")

	noUser := run(t, []string{"plug", "claude-code", "--json"})

	assert.Equal(t, cli.ExitMachine, noUser.code)
	assert.Contains(t, noUser.errOut, "find the home folder")

	homes(t)
	t.Setenv("CLAUDE_CONFIG_DIR", ".claude-work")

	relative := run(t, []string{"plug", "claude-code", "--json"})

	assert.Equal(t, cli.ExitMachine, relative.code)
	assert.Contains(t, relative.errOut, "INVALID_AGENT_FOLDER")
}

func TestPlugRefusesAProgramGoRunBuilt(t *testing.T) {
	homes(t)
	built := filepath.Join(kitconfig.TempDir(), "go-build1234", "b001", "exe", "remember")
	d := deps(t)
	d.Executable = func() (string, error) { return built, nil }

	r := runDeps(t, nil, []string{"plug", "claude-code", "--json"}, d)

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: "+built+" is in the folder of temporary files, where `go run` builds a program that goes away "+
		"with it: install remember with `go install github.com/hubloo/remember@latest`, then ask that one for the plug\n", r.errOut)
	assert.Empty(t, r.out)
}

func TestPlugSaysWhenItCannotFindTheProgram(t *testing.T) {
	homes(t)
	d := deps(t)
	d.Executable = func() (string, error) { return "", errors.New("no such program") }

	r := runDeps(t, nil, []string{"plug", "claude-code", "--json"}, d)

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Equal(t, "remember: find the remember that runs: no such program\n", r.errOut)
}

func TestPlugReportsAWriterThatFails(t *testing.T) {
	homes(t)

	code := execute(t, []string{"plug", "claude-code", "--json"}, &failAfter{n: 0})

	assert.Equal(t, cli.ExitFailed, code)
}
