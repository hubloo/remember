package claudecode_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/agent"
	agentclaudecode "github.com/hubloo/remember/internal/agent/claudecode"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/claudecode"
	modelclaude "github.com/hubloo/remember/internal/model/claudecode"
)

// script is the claude of the tests, made once: macOS takes up to a second to look at an
// executable the first time it runs, which a link to it does not cost again. It answers from the
// files of the folder of the link that runs it: version, status and code, the code it exits with;
// it hangs when the folder holds hang. It writes the environment and the folder it runs in, when
// asked for its status, to env and cwd.
var script string

// claude names the programs it runs by their paths: a test may leave it a PATH of its own.
const claude = `#!/bin/sh
dir=$(/usr/bin/dirname "$0")
[ -e "$dir/hang" ] && exec /bin/sleep 60
case "$1" in
--version) /bin/cat "$dir/version"; exit "$(/bin/cat "$dir/code")" ;;
auth) [ "$2 $3" = 'status --json' ] || exit 9
  /usr/bin/env >"$dir/env"; /bin/pwd >"$dir/cwd"
  /bin/cat "$dir/status"; echo 'you@example.com' >&2; exit "$(/bin/cat "$dir/code")" ;;
esac
exit 8
`

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "claudecode-")
	if err != nil {
		panic(err)
	}
	script = filepath.Join(dir, "claude")
	if err := os.WriteFile(script, []byte(claude), 0o700); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// fake makes a folder whose claude prints version for --version and status for auth status, then
// exits with code; it returns the folder.
func fake(t *testing.T, version, status string, code int) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.Symlink(script, filepath.Join(dir, "claude")))
	answer(t, dir, version, status, code)
	return dir
}

// answer sets what the claude of dir answers.
func answer(t *testing.T, dir, version, status string, code int) {
	t.Helper()
	for name, content := range map[string]string{"version": version + "\n", "status": status + "\n", "code": strconv.Itoa(code)} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
}

func TestClaudeCodeNamesItself(t *testing.T) {
	t.Parallel()
	agent, provider := claudecode.NewAgent(config.Home{Dir: t.TempDir()}), claudecode.NewProvider()

	assert.Equal(t, "claude-code", agent.Name())
	assert.Equal(t, "Claude Code", agent.Title())
	assert.Equal(t, "claude-code", provider.Type())
	assert.Equal(t, "Claude Code", provider.Title())
	assert.Equal(t, "claude", provider.Command())
}

func TestFindReadsTheVersionOfClaudeInAPath(t *testing.T) {
	t.Parallel()
	dir := fake(t, "2.1.336 (Claude Code)", "", 0)
	path := strings.Join([]string{"relative/bin", t.TempDir(), dir}, string(os.PathListSeparator))

	program, err := claudecode.NewProvider().Find(t.Context(), path)

	require.NoError(t, err)
	assert.Equal(t, doctor.Program{Path: filepath.Join(dir, "claude"), Version: "2.1.336"}, program)
}

func TestFindReadsTheVersionOfClaudeInThePathOfTheDoctor(t *testing.T) {
	dir := fake(t, "2.1.336", "", 0)
	t.Setenv("PATH", dir)

	program, err := claudecode.NewAgent(config.Home{Dir: t.TempDir()}).Find(t.Context(), "")

	require.NoError(t, err)
	assert.Equal(t, doctor.Program{Path: filepath.Join(dir, "claude"), Version: "2.1.336"}, program)
}

func TestFindKeepsAVersionItCannotRead(t *testing.T) {
	t.Parallel()
	dir := fake(t, "Claude Code, the latest", "", 0)

	program, err := claudecode.NewProvider().Find(t.Context(), dir)

	require.NoError(t, err)
	assert.Equal(t, doctor.Program{Path: filepath.Join(dir, "claude")}, program)
}

func TestFindSaysWhenNoFolderHoldsClaude(t *testing.T) {
	t.Parallel()
	notExecutable := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(notExecutable, "claude"), nil, 0o600))

	_, err := claudecode.NewProvider().Find(t.Context(), t.TempDir()+string(os.PathListSeparator)+notExecutable)

	require.ErrorIs(t, err, doctor.ErrNotInstalled)
}

func TestFindSaysWhenThePathOfTheDoctorHoldsNoClaude(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	_, err := claudecode.NewAgent(config.Home{Dir: t.TempDir()}).Find(t.Context(), "")

	require.ErrorIs(t, err, doctor.ErrNotInstalled)
}

func TestFindRefusesAClaudeOfTheCurrentFolder(t *testing.T) {
	t.Setenv("PATH", ".")
	t.Chdir(fake(t, "2.1.336", "", 0))

	_, err := claudecode.NewAgent(config.Home{Dir: t.TempDir()}).Find(t.Context(), "")

	require.Error(t, err)
	require.NotErrorIs(t, err, doctor.ErrNotInstalled)
}

func TestFindInstalledFindsClaudeWhereTheServerDoes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	installed := fake(t, "2.1.336", "", 0)
	var asked string

	program, err := claudecode.NewProviderWith(func(home string) (string, error) {
		asked = home
		return filepath.Join(installed, "claude"), nil
	}).FindInstalled(t.Context())

	require.NoError(t, err)
	assert.Equal(t, home, asked, "the places under the home folder of the user")
	assert.Equal(t, doctor.Program{Path: filepath.Join(installed, "claude"), Version: "2.1.336"}, program)
}

func TestFindInstalledLooksWithoutAHomeFolder(t *testing.T) {
	t.Setenv("HOME", "")
	asked := "unset"

	_, err := claudecode.NewProviderWith(func(home string) (string, error) {
		asked = home
		return "", modelclaude.ErrNotInstalled
	}).FindInstalled(t.Context())

	require.ErrorIs(t, err, doctor.ErrNotInstalled)
	assert.Empty(t, asked)
}

func TestFindInstalledFailsWhenItCannotLook(t *testing.T) {
	t.Parallel()

	_, err := claudecode.NewProviderWith(func(string) (string, error) {
		return "", errors.New("permission denied")
	}).FindInstalled(t.Context())

	require.EqualError(t, err, "find claude: permission denied")
}

func TestFindInstalledLooksWhereTheInstallersPutClaude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700))
	answer(t, filepath.Join(home, ".local", "bin"), "2.1.336", "", 0)
	require.NoError(t, os.Symlink(script, filepath.Join(home, ".local", "bin", "claude")))

	program, err := claudecode.NewProvider().FindInstalled(t.Context())

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, ".local", "bin", "claude"), program.Path)
}

func TestFindFailsAClaudeThatCannotSayItsVersion(t *testing.T) {
	t.Parallel()
	dir := fake(t, "", "", 3)

	_, err := claudecode.NewProvider().Find(t.Context(), dir)

	require.ErrorContains(t, err, "--version: exit status 3")
}

func TestLoginReadsHowClaudeAuthenticates(t *testing.T) {
	t.Parallel()
	dir := fake(t, "", "", 0)
	for status, want := range map[string]doctor.Login{
		`{"loggedIn":true,"authMethod":"claude.ai","email":"you@example.com","orgName":"Example"}`: {LoggedIn: true, Method: "claude.ai"},
		`{"loggedIn":true,"authMethod":"you@example.com"}`:                                         {LoggedIn: true},
		`{"loggedIn":false,"apiProvider":"bedrock"}`:                                               {LoggedIn: true, Method: "bedrock"},
		`{"loggedIn":false,"apiProvider":"firstParty"}`:                                            {},
		`{"loggedIn":false}`: {},
	} {
		answer(t, dir, "2.1.336", status, 1)

		login, err := claudecode.NewProvider().Login(t.Context(), doctor.Program{Path: filepath.Join(dir, "claude")}, doctor.Start{})

		require.NoError(t, err, status)
		assert.Equal(t, want, login, status)
	}
}

func TestLoginFailsAStatusItCannotRead(t *testing.T) {
	t.Parallel()
	dir := fake(t, "", "", 0)
	for status, want := range map[string]string{
		`not json`:           "claude auth status printed no status: run `claude update`",
		`{"authMethod":"x"}`: "claude auth status says nothing of the login: run `claude update`",
	} {
		answer(t, dir, "2.1.336", status, 0)

		_, err := claudecode.NewProvider().Login(t.Context(), doctor.Program{Path: filepath.Join(dir, "claude")}, doctor.Start{})

		require.EqualError(t, err, want)
	}
}

func TestLoginFailsAClaudeThatFails(t *testing.T) {
	t.Parallel()
	dir := fake(t, "2.1.336", "", 2)

	_, err := claudecode.NewProvider().Login(t.Context(), doctor.Program{Path: filepath.Join(dir, "claude")}, doctor.Start{})

	require.EqualError(t, err, "run claude auth status: exit status 2")
	assert.NotContains(t, err.Error(), "example.com", "what claude prints on its error is left out")
}

func TestLoginKeepsTheBeginningOfALongOutput(t *testing.T) {
	t.Parallel()
	dir := fake(t, "", `{"loggedIn":true}`+strings.Repeat(" x", 100_000), 0)

	_, err := claudecode.NewProvider().Login(t.Context(), doctor.Program{Path: filepath.Join(dir, "claude")}, doctor.Start{})

	require.EqualError(t, err, "claude auth status printed no status: run `claude update`")
}

func TestLoginStopsAClaudeThatHangs(t *testing.T) {
	t.Parallel()
	dir := fake(t, "", "", 0)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "hang"), nil, 0o600))
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	_, err := claudecode.NewProvider().Login(ctx, doctor.Program{Path: filepath.Join(dir, "claude")}, doctor.Start{})

	require.ErrorContains(t, err, "run claude auth status")
}

// ran returns the environment and the folder the claude of dir ran in, the last time it was asked
// for its status.
func ran(t *testing.T, dir string) ([]string, string) {
	t.Helper()
	env, err := os.ReadFile(filepath.Join(dir, "env"))
	require.NoError(t, err)
	cwd, err := os.ReadFile(filepath.Join(dir, "cwd"))
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(env)), "\n"), strings.TrimSpace(string(cwd))
}

func TestLoginRunsClaudeAsTheServerStartedWithTheSessionWould(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "0")
	t.Setenv("REMEMBER_DOCTOR_TEST", "kept")
	t.Chdir(t.TempDir())
	dir := fake(t, "2.1.336", `{"loggedIn":false}`, 1)

	login, err := claudecode.NewProvider().Login(t.Context(), doctor.Program{Path: filepath.Join(dir, "claude")},
		doctor.Start{Path: "/usr/bin:/bin", WithSession: true})

	require.NoError(t, err)
	assert.False(t, login.LoggedIn, "the key of the shell never reaches the server")
	env, cwd := ran(t, dir)
	assert.Equal(t, "/", cwd, "no project of the folder of the doctor changes it")
	assert.Contains(t, env, "PATH=/usr/bin:/bin")
	assert.Contains(t, env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	assert.Contains(t, env, "CLAUDE_CODE_ENABLE_TELEMETRY=0")
	assert.Contains(t, env, "REMEMBER_DOCTOR_TEST=kept")
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		assert.NotContains(t, []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_USE_BEDROCK", "CLAUDECODE"}, name)
	}
}

func TestLoginRunsClaudeWithTheCredentialsOfTheShellForAServerOfTheShell(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin")
	dir := fake(t, "2.1.336", `{"loggedIn":true,"authMethod":"api_key"}`, 0)

	_, err := claudecode.NewProvider().Login(t.Context(), doctor.Program{Path: filepath.Join(dir, "claude")}, doctor.Start{})

	require.NoError(t, err)
	env, _ := ran(t, dir)
	assert.Contains(t, env, "ANTHROPIC_API_KEY=test-key", "remember serve takes the environment of its shell")
	assert.Contains(t, env, "PATH=/usr/bin:/bin:/usr/sbin")
	assert.NotContains(t, env, "CLAUDECODE=1")
}

func TestModuleGivesClaudeCodeToTheDoctor(t *testing.T) {
	t.Parallel()
	var agents []doctor.Agent
	var providers []doctor.Provider

	fxtest.New(t, fx.Supply(config.Home{Dir: t.TempDir()}), claudecode.Module, fx.Invoke(fx.Annotate(func(a []doctor.Agent, p []doctor.Provider) {
		agents, providers = a, p
	}, fx.ParamTags(`group:"doctor.agents"`, `group:"doctor.providers"`)))).RequireStart().RequireStop()

	require.Len(t, agents, 1)
	require.Len(t, providers, 1)
	assert.Equal(t, "claude-code", agents[0].Name())
	assert.Equal(t, "claude-code", providers[0].Type())
}

func TestStatusReadsTheSettingsOfTheFolderInUse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	settings := filepath.Join(moved, "settings.json")
	require.NoError(t, os.WriteFile(settings, []byte(`{"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}, `+
		`"hooks": {"Stop": [{"hooks": [`+
		`{"type": "command", "command": "/opt/remember/bin/remember hook turn-end"}]}]}}`), 0o600))

	status, err := claudecode.NewAgent(config.Home{Dir: t.TempDir()}).Status(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []string{"/opt/remember/bin/remember"}, status.Programs)
	assert.True(t, status.MemoryOff)
	assert.False(t, status.Server)
	assert.Equal(t, settings, status.Files[0])
}

func TestStatusReadsTheSettingsOfTheHomeFolderByDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	status, err := claudecode.NewAgent(config.Home{Dir: t.TempDir()}).Status(t.Context())

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, ".claude", "settings.json"), status.Files[0])
	assert.Empty(t, status.Programs)
	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing made")
}

func TestStatusRefusesAFolderThatIsNotAbsolute(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "claude")

	_, err := claudecode.NewAgent(config.Home{Dir: t.TempDir()}).Status(t.Context())

	require.ErrorIs(t, err, config.ErrInvalidAgentFolder)
}

// setupClaude is a claude Setup runs: it says a version Remember plugs into, and registers and
// removes the MCP server of Remember in the configuration Claude Code reads.
const setupClaude = `#!/bin/sh
config="${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json"
case "$1 $2" in
"--version ") echo "2.1.120 (Claude Code)" ;;
"mcp add-json") printf '{"mcpServers": {"remember": %s}}\n' "$6" >"$config" ;;
"mcp remove") echo '{}' >"$config" ;;
*) exit 1 ;;
esac
`

// setUpRemember sets Remember up in Claude Code, its settings in a folder the user moved them to,
// with a program of a name other than remember; it returns the home of Remember, the program and
// the file of the settings.
func setUpRemember(t *testing.T) (config.Home, string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	home := config.Home{Dir: t.TempDir()}
	bin := t.TempDir()
	program := filepath.Join(bin, "remember-dev")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\n"), 0o700)) //nolint:gosec // an executable
	claude := filepath.Join(bin, "claude")
	require.NoError(t, os.WriteFile(claude, []byte(setupClaude), 0o700)) //nolint:gosec // an executable
	folders := agent.Folders{Home: os.Getenv("HOME"), Config: moved, State: home.Agents()}
	_, err := agentclaudecode.NewWith(folders, agentclaudecode.Options{Binary: claude}).Setup(t.Context(), agent.SetupOptions{Program: program})
	require.NoError(t, err)
	return home, program, filepath.Join(moved, "settings.json")
}

func TestStatusKnowsAProgramOfAnyNameThatSetupInstalled(t *testing.T) {
	home, program, _ := setUpRemember(t)

	result := doctor.NewSetupCheck(claudecode.NewAgent(home)).Run(t.Context())

	assert.Equal(t, doctor.StatusOK, result.Status, result.Finding)
	assert.Contains(t, result.Finding, program)
}

func TestTheSetupCheckAsksToSetUpAgainOverTheMemoryAnOlderSetupTurnedOff(t *testing.T) {
	home, _, settings := setUpRemember(t)
	const variable = ",\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"1\"\n  }"
	data, err := os.ReadFile(settings)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(data), variable), string(data))
	require.NoError(t, os.WriteFile(settings, []byte(strings.Replace(string(data), variable, "", 1)), 0o600))

	result := doctor.NewSetupCheck(claudecode.NewAgent(home)).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status, result.Finding)
	assert.Contains(t, result.Finding, "its own memory is off only in the sessions whose environment leaves it off")
	assert.Equal(t, "run `remember setup claude-code` again", result.Fix)
}

func TestTheSetupCheckReadsTheVariableOfTheMemoryAsClaudeCodeDoes(t *testing.T) {
	const memory = "\"autoMemoryEnabled\": false,\n  \"env\": {\n    \"CLAUDE_CODE_DISABLE_AUTO_MEMORY\": \"1\"\n  }"
	for _, c := range []struct {
		memory string
		want   doctor.Status
		fix    string
	}{
		{`"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "true"}`, doctor.StatusOK, ""},
		{`"autoMemoryEnabled": true, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}`, doctor.StatusOK, ""},
		{
			`"autoMemoryEnabled": false, "env": {"CLAUDE_CODE_DISABLE_AUTO_MEMORY": ""}`, doctor.StatusWarn,
			"run `remember setup claude-code` again",
		},
	} {
		home, _, settings := setUpRemember(t)
		data, err := os.ReadFile(settings)
		require.NoError(t, err)
		require.Equal(t, 1, strings.Count(string(data), memory), string(data))
		require.NoError(t, os.WriteFile(settings, []byte(strings.Replace(string(data), memory, c.memory, 1)), 0o600))

		result := doctor.NewSetupCheck(claudecode.NewAgent(home)).Run(t.Context())

		assert.Equal(t, c.want, result.Status, "%s: %s", c.memory, result.Finding)
		assert.Equal(t, c.fix, result.Fix, c.memory)
	}
}
