package claudecode_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/claudecode"
	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/mocks"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

func TestFactoryRunsTheTypeClaudeCode(t *testing.T) {
	assert.Equal(t, "claude-code", claudecode.NewFactory(config.Home{Dir: t.TempDir()}, secrettest.NewFake(nil), newPeople(), zerolog.Nop()).Type())
}

func TestNewRefusesAModelItCannotRun(t *testing.T) {
	tests := []struct {
		name     string
		model    string
		settings string
		effort   model.Effort
		says     string
	}{
		{"no model", "", "", "", `the provider "claude" is given no model`},
		{"a base URL that is no URL", "haiku", "base_url: '://nowhere'\n", "", "not an http or https URL"},
		{"a base URL of another scheme", "haiku", "base_url: ftp://127.0.0.1:9\n", "", "not an http or https URL"},
		{"a base URL without a host", "haiku", "base_url: http:///v1\n", "", "not an http or https URL"},
		{"a setting the type does not take", "haiku", "base_url: http://127.0.0.1:9\nmodel: opus\n", "", `[2:1] unknown field "model"`},
		{"an effort of another vocabulary", "haiku", "", "xhigh", `is given the effort "xhigh"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := model.Spec{Provider: "claude", Model: tt.model, Settings: settingsOf(t, tt.settings), Effort: tt.effort}

			_, err := claudecode.NewFactory(config.Home{Dir: t.TempDir()}, secrettest.NewFake(nil), newPeople(), zerolog.Nop()).New(spec)

			require.ErrorIs(t, err, model.ErrInvalidConfig)
			assert.Contains(t, err.Error(), tt.says)
		})
	}
}

func TestCompleteAnswersTheResultOfClaude(t *testing.T) {
	f := newFakeClaude(t)
	usage := model.Usage{InputTokens: 12, OutputTokens: 5, CacheReadTokens: 3, CacheWriteTokens: 2}
	f.succeed("pong", usage)

	resp, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	assert.Equal(t, model.Response{Text: "pong", Usage: usage}, resp)
}

func TestCompleteRunsClaudeInPrintModeWithTheModelOfItsRole(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	m := newModel(t, f, model.Spec{Provider: "claude", Model: "claude-sonnet-4-6"}, secrettest.NewFake(nil), serverEnv(t))

	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	args := f.args()
	assert.Contains(t, args, "--print")
	assert.Contains(t, args, "--output-format=json")
	assert.Contains(t, args, "--model=claude-sonnet-4-6")
	assert.Contains(t, args, "--no-session-persistence")
}

func TestCompleteLoadsNoneOfTheCustomizationsOfTheAccount(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	args := f.args()
	require.Len(t, args, 11)
	assert.True(t, strings.HasPrefix(args[3], "--system-prompt-file="), "the instructions are in a file")
	args[3] = "--system-prompt-file=…"
	assert.True(t, strings.HasPrefix(args[6], "--settings="), "the call lays settings over the account's")
	args[6] = "--settings=…"
	assert.Equal(t, []string{
		"--print",
		"--output-format=json",
		"--model=haiku",
		"--system-prompt-file=…",
		"--safe-mode",
		"--setting-sources=user",
		"--settings=…",
		"--strict-mcp-config",
		"--tools=",
		"--disable-slash-commands",
		"--no-session-persistence",
	}, args)
	settings := f.settings()
	assert.True(t, settings.DisableAllHooks, "no hook runs")
	assert.Equal(t, []string{"Read", "Edit", "Write", "Bash", "WebFetch", "WebSearch"}, settings.Permissions.Deny)
	assert.Equal(t, "1", f.env()["REMEMBER_INTERNAL"], "the hooks of Remember know the call is the server's")
}

func TestCompleteLaysItsVariablesOverTheSettingsOfTheAccount(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	spec := model.Spec{Provider: "claude", Model: "haiku", Settings: settingsOf(t, "base_url: http://127.0.0.1:9\n")}
	env := serverEnv(t, "CLAUDE_CODE_MAX_RETRIES=10")

	_, err := newModel(t, f, spec, secrettest.NewFake(nil), env).Complete(t.Context(), model.Request{Prompt: "ping", MaxOutputTokens: 300})

	require.NoError(t, err)
	want := map[string]string{
		"REMEMBER_INTERNAL":                        "1",
		"ANTHROPIC_BASE_URL":                       "http://127.0.0.1:9",
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS":            "300",
		"CLAUDE_CODE_MAX_RETRIES":                  "2",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		"CLAUDE_CODE_ENABLE_TELEMETRY":             "0",
	}
	assert.Equal(t, want, f.settings().Env, "the settings of the call hold its variables")
	got := f.env()
	for name, value := range want {
		assert.Equal(t, value, got[name], "the environment of claude holds %s", name)
	}
}

func TestCompleteThinksAtTheEffortOfTheRequest(t *testing.T) {
	for _, effort := range model.Efforts() {
		t.Run(string(effort), func(t *testing.T) {
			f := newFakeClaude(t)
			f.succeed("pong", model.Usage{})
			spec := haiku
			spec.Effort = model.EffortLow
			env := serverEnv(t, "CLAUDE_CODE_EFFORT_LEVEL=xhigh")

			_, err := newModel(t, f, spec, secrettest.NewFake(nil), env).
				Complete(t.Context(), model.Request{Prompt: "ping", Effort: effort})

			require.NoError(t, err)
			settings := f.settings()
			assert.Equal(t, string(effort), settings.EffortLevel)
			assert.Equal(t, string(effort), settings.Env["CLAUDE_CODE_EFFORT_LEVEL"], "the account cannot change it")
			assert.Equal(t, string(effort), f.env()["CLAUDE_CODE_EFFORT_LEVEL"], "the server cannot change it")
		})
	}
}

func TestCompleteThinksAtTheEffortOfItsRoleForARequestThatNamesNone(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	spec := haiku
	spec.Effort = model.EffortMedium

	_, err := newModel(t, f, spec, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	assert.Equal(t, "medium", f.settings().EffortLevel)
	assert.Equal(t, "medium", f.env()["CLAUDE_CODE_EFFORT_LEVEL"])
}

func TestCompleteLeavesTheEffortToClaudeWithoutOne(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	settings := f.settings()
	assert.Empty(t, settings.EffortLevel)
	assert.NotContains(t, settings.Env, "CLAUDE_CODE_EFFORT_LEVEL")
	for _, arg := range f.args() {
		if value, ok := strings.CutPrefix(arg, "--settings="); ok {
			assert.NotContains(t, value, "effortLevel")
		}
	}
}

func TestCompleteRunsClaudeOutsideTheSessionThatStartedTheServer(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	env := serverEnv(t, "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CODE_SSE_PORT=41234")

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), env).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	got := f.env()
	for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT"} {
		assert.NotContains(t, got, name)
	}
	assert.Equal(t, "kept", got["SERVER_SETTING"])
}

func TestCompleteGivesThePromptOnTheInputAndTheInstructionsInAFile(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	req := model.Request{System: "Answer in one word.\nNever more.", Prompt: "ping\nand pong"}

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), req)

	require.NoError(t, err)
	assert.Equal(t, req.Prompt, f.read("stdin"))
	assert.Equal(t, req.System, f.read("system"))
	for _, arg := range f.args() {
		assert.NotContains(t, arg, "ping", "the prompt is in no argument")
		assert.NotContains(t, arg, "Answer", "the instructions are in no argument")
	}
}

func TestCompleteSendsAPromptThatStartsWithASlashAfterALineBreak(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "/clear the cache"})

	require.NoError(t, err)
	assert.Equal(t, "\n/clear the cache", f.read("stdin"))
}

func TestCompleteSendsAnyOtherPromptAsItIs(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: " /clear and @/etc/hosts"})

	require.NoError(t, err)
	assert.Equal(t, " /clear and @/etc/hosts", f.read("stdin"))
}

func TestCompleteGivesTheSchemaAndAnswersTheValueThatFollowsIt(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed(`{"answer": "pong"}`, model.Usage{})
	schema := "{\n  \"type\": \"object\",\n  \"required\": [\"answer\"]\n}"

	resp, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Schema: json.RawMessage(schema)})

	require.NoError(t, err)
	assert.JSONEq(t, `{"answer":"pong"}`, resp.Text)
	assert.Contains(t, f.args(), `--json-schema={"type":"object","required":["answer"]}`)
}

func TestCompleteAsksForNoSchemaWithoutOne(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	for _, arg := range f.args() {
		assert.NotContains(t, arg, "--json-schema")
	}
}

func TestCompleteRunsEveryCallInTheEmptyFolderOfTheCalls(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	home := config.Home{Dir: t.TempDir()}
	m := newModelIn(t, home, f, haiku, secrettest.NewFake(nil), serverEnv(t))
	work, err := filepath.EvalSymlinks(home.Dir)
	require.NoError(t, err)
	work = filepath.Join(work, "server", "model", "work")

	for range 2 {
		_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.NoError(t, err)
		assert.Equal(t, work, strings.TrimSpace(f.read("pwd")), "claude runs in the folder of the calls")
		assert.Empty(t, f.read("listing"), "the folder is empty")
	}
	info, err := os.Stat(work)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "the owner of the server alone opens the folder")
}

func TestCompleteGivesTheInstructionsInAPrivateFileItRemovesAfterwards(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
		Complete(t.Context(), model.Request{System: "Answer in one word.", Prompt: "ping"})

	require.NoError(t, err)
	assert.Equal(t, "-rw-------", strings.TrimSpace(f.read("system-mode")), "the owner of the server alone reads them")
	for _, arg := range f.args() {
		if system, ok := strings.CutPrefix(arg, "--system-prompt-file="); ok {
			assert.NoFileExists(t, system, "the instructions are removed after the call")
		}
	}
}

func TestCompleteGivesClaudeTheEnvironmentOfTheServer(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	env := f.env()
	assert.Equal(t, "kept", env["SERVER_SETTING"])
	assert.NotContains(t, env, "ANTHROPIC_API_KEY")
	assert.NotContains(t, env, "ANTHROPIC_BASE_URL")
	assert.NotContains(t, env, "CLAUDE_CODE_MAX_OUTPUT_TOKENS")
}

func TestCompleteBoundsTheAnswerThroughTheEnvironment(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	env := serverEnv(t, "CLAUDE_CODE_MAX_OUTPUT_TOKENS=32000")

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), env).Complete(t.Context(), model.Request{Prompt: "ping", MaxOutputTokens: 300})

	require.NoError(t, err)
	assert.Equal(t, "300", f.env()["CLAUDE_CODE_MAX_OUTPUT_TOKENS"])
}

func TestCompleteBoundsTheRetriesOfClaude(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	env := serverEnv(t, "CLAUDE_CODE_MAX_RETRIES=10")

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), env).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	assert.Equal(t, "2", f.env()["CLAUDE_CODE_MAX_RETRIES"])
}

func TestCompleteKeepsClaudeToTheRequestsOfTheModel(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	env := serverEnv(t, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=0", "CLAUDE_CODE_ENABLE_TELEMETRY=1")

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), env).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	got := f.env()
	assert.Equal(t, "1", got["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"])
	assert.Equal(t, "0", got["CLAUDE_CODE_ENABLE_TELEMETRY"])
}

func TestCompleteGivesClaudeTheKeyOfTheProviderAlone(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	env := serverEnv(t, "ANTHROPIC_API_KEY=sk-of-the-server", "ANTHROPIC_AUTH_TOKEN=token-of-the-server",
		"CLAUDE_CODE_OAUTH_TOKEN=oauth-of-the-server", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_USE_VERTEX=1",
		"CLAUDE_CODE_USE_FOUNDRY=1")

	_, err := newModel(t, f, haiku, secrettest.NewFake(map[string]string{"claude": "sk-of-the-provider"}), env).
		Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	got := f.env()
	settings := f.settings()
	assert.Equal(t, "sk-of-the-provider", got["REMEMBER_MODEL_KEY"])
	helper := exec.CommandContext(t.Context(), "/bin/sh", "-c", settings.APIKeyHelper)
	helper.Env = []string{"REMEMBER_MODEL_KEY=" + got["REMEMBER_MODEL_KEY"]}
	printed, err := helper.Output()
	require.NoError(t, err)
	assert.Equal(t, "sk-of-the-provider", string(printed), "the helper of the key prints it")
	for _, name := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	} {
		assert.NotContains(t, got, name, "the key is the one credential")
		assert.Contains(t, settings.Env, name, "the settings of the account cannot set %s", name)
		assert.Empty(t, settings.Env[name], "the settings of the account cannot set %s", name)
	}
	for _, arg := range f.args() {
		assert.NotContains(t, arg, "sk-of-the-provider", "the key is in no argument")
	}
}

func TestCompleteRunsWithTheBaseURLOfTheProvider(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	spec := model.Spec{Provider: "claude", Model: "haiku", Settings: settingsOf(t, "base_url: http://127.0.0.1:9\n")}

	_, err := newModel(t, f, spec, secrettest.NewFake(map[string]string{"claude": "sk-of-the-provider"}), serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:9", f.env()["ANTHROPIC_BASE_URL"])
	assert.Equal(t, "http://127.0.0.1:9", f.settings().Env["ANTHROPIC_BASE_URL"])
}

func TestCompleteSendsAKeyInClearOnlyToThisMachine(t *testing.T) {
	tests := []struct {
		baseURL string
		key     bool
		refused bool
	}{
		{"http://192.168.1.10:8080", true, true},
		{"http://gateway.example.com", true, true},
		{"http://127.0.0.1:9", true, false},
		{"http://localhost:9", true, false},
		{"http://[::1]:9", true, false},
		{"https://gateway.example.com", true, false},
		{"http://gateway.example.com", false, false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s, key %t", tt.baseURL, tt.key), func(t *testing.T) {
			f := newFakeClaude(t)
			f.succeed("pong", model.Usage{})
			spec := model.Spec{Provider: "claude", Model: "haiku", Settings: settingsOf(t, "base_url: "+tt.baseURL+"\n")}
			keys := map[string]string{}
			if tt.key {
				keys["claude"] = "sk-of-the-provider"
			}

			_, err := newModel(t, f, spec, secrettest.NewFake(keys), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

			if !tt.refused {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
			require.NotErrorIs(t, err, model.ErrUnavailable, "the work of the people with their own goes on")
			assert.Contains(t, err.Error(), "give it an https base URL")
			assert.False(t, f.ran(), "claude did not run")
		})
	}
}

func TestCompleteKeepsTheLoginOfTheAccountWithoutAKey(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	env := serverEnv(t, "ANTHROPIC_API_KEY=sk-of-the-server", "ANTHROPIC_AUTH_TOKEN=token-of-the-server")

	_, err := newModel(t, f, haiku, secrettest.NewFake(map[string]string{"other": "sk-of-another-provider"}), env).
		Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	got := f.env()
	assert.Equal(t, "sk-of-the-server", got["ANTHROPIC_API_KEY"])
	assert.Equal(t, "token-of-the-server", got["ANTHROPIC_AUTH_TOKEN"])
	assert.NotContains(t, got, "REMEMBER_MODEL_KEY")
	settings := f.settings()
	assert.Empty(t, settings.APIKeyHelper)
	assert.NotContains(t, settings.Env, "ANTHROPIC_API_KEY")
	assert.NotContains(t, settings.Env, "ANTHROPIC_AUTH_TOKEN")
}

func TestCompleteAsksTheKeyOfItsProvider(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	k := mocks.NewReader(t)
	k.EXPECT().Key(mock.Anything, "claude").Return("", false, nil).Once()

	_, err := newModel(t, f, haiku, k, serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
}

func TestCompleteIsUnavailableWhenTheKeysFail(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	k := mocks.NewReader(t)
	k.EXPECT().Key(mock.Anything, "claude").Return("", false, errors.New("the store is sealed")).Once()

	_, err := newModel(t, f, haiku, k, serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrUnavailable)
	assert.False(t, f.ran(), "claude did not run")
}

func TestCompleteHoldsTheWorkThatRunsWithAKeyOfTheProviderThatDoesNotOpen(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	k := mocks.NewReader(t)
	k.EXPECT().Key(mock.Anything, "claude").Return("", false, fmt.Errorf("open the key of claude: %w", secret.ErrUnsealable))
	p := newPeople()
	p.give(theirs(""))
	m := newModelFor(t, f, haiku, k, p, serverEnv(t))

	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.NotErrorIs(t, err, model.ErrUnavailable, "the work of the people with their own goes on")
	assert.Contains(t, err.Error(), "does not open under the key of the server")
	assert.False(t, f.ran(), "claude did not run")
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})
	require.NoError(t, err)
}

func TestCompleteIsUnavailableWithoutClaude(t *testing.T) {
	factory := claudecode.NewFactoryWith(config.Home{Dir: t.TempDir()}, secrettest.NewFake(nil), newPeople(), zerolog.Nop(),
		func() (string, error) { return "", errors.New("not found") },
		func() []string { return serverEnv(t) })
	m, err := factory.New(haiku)
	require.NoError(t, err)

	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrUnavailable)
	assert.Contains(t, err.Error(), "claude is not installed")
}

func TestCompleteIsUnavailableWhenClaudeCannotStart(t *testing.T) {
	f := newFakeClaude(t)
	f.path = filepath.Join(t.TempDir(), "claude")
	require.NoError(t, os.WriteFile(f.path, []byte("#!/bin/sh\n"), 0o600))

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrUnavailable)
}

func TestCompleteFailsWhenClaudePrintsNoResult(t *testing.T) {
	f := newFakeClaude(t)
	f.print("Segmentation fault\n", 139)

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrFailed)
	assert.Contains(t, err.Error(), "claude printed no result")
}

func TestCompleteReadsTheResultAfterOtherLines(t *testing.T) {
	f := newFakeClaude(t)
	f.print("a warning\n"+`{"type":"result","subtype":"success","result":"pong"}`+"\n\n", 0)

	resp, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Text)
}

func TestCompleteFailsWhenTheAnswerDoesNotFollowTheSchema(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Schema: json.RawMessage(`{"type":"object"}`)})

	require.ErrorIs(t, err, model.ErrFailed)
	assert.Contains(t, err.Error(), "the answer does not follow the schema")
}

func TestCompleteSendsNothingForAnInvalidRequest(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{})

	require.ErrorIs(t, err, model.ErrInvalidRequest)
	assert.False(t, f.ran(), "claude did not run")
}

func TestCompleteEndsWithTheErrorOfAContextThatEnded(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(ctx, model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, model.ErrTimeout)
}

func TestCompleteEndsAtTheTimeoutOfTheRequest(t *testing.T) {
	f := newFakeClaude(t)
	f.hang()

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Timeout: 100 * time.Millisecond})

	require.ErrorIs(t, err, model.ErrTimeout)
	require.NotErrorIs(t, err, model.ErrCredentialsUnavailable, "the server's credentials are not held for a slow answer")
	assert.Contains(t, err.Error(), "claude gave no answer within 100ms")
}

func TestCompleteStopsClaudeAndItsChildren(t *testing.T) {
	f := newFakeClaude(t)
	f.hang()
	m := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := m.Complete(ctx, model.Request{Prompt: "ping"})
		done <- err
	}()
	require.Eventually(t, func() bool { _, err := os.Stat(filepath.Join(f.dir, "child")); return err == nil },
		10*time.Second, 10*time.Millisecond, "claude started its child")
	child, err := strconv.Atoi(strings.TrimSpace(f.read("child")))
	require.NoError(t, err)

	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the call did not end with its context")
	}
	assert.Eventually(t, func() bool { return syscall.Kill(child, 0) != nil },
		10*time.Second, 10*time.Millisecond, "the child of claude is stopped with it")
}

func TestCompleteStopsWhatClaudeLeftRunning(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	f.linger()

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	child := f.child()
	assert.Eventually(t, func() bool { return syscall.Kill(child, 0) != nil },
		10*time.Second, 10*time.Millisecond, "the child claude left is stopped")
}

func TestLocateFindsTheClaudeOfThePath(t *testing.T) {
	f := newFakeClaude(t)
	t.Setenv("PATH", filepath.Dir(f.path))

	got, err := claudecode.Locate()

	require.NoError(t, err)
	assert.Equal(t, f.path, got)
}

func TestLocateLooksWhereTheInstallersPutClaude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", home)
	installed := executable(t, filepath.Join(home, ".local", "bin", "claude"))

	got, err := claudecode.Locate()

	require.NoError(t, err)
	assert.Equal(t, installed, got)
}

func TestFirstExecutableSkipsWhatCannotRun(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "folder", "claude"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "plain"), nil, 0o600))
	elsewhere := executable(t, filepath.Join(t.TempDir(), "claude"))

	got, err := claudecode.FirstExecutable(home, []string{"missing", "folder/claude", "plain", elsewhere})

	require.NoError(t, err)
	assert.Equal(t, elsewhere, got)
}

func TestFirstExecutableLeavesOutTheHomeWithoutOne(t *testing.T) {
	home := t.TempDir()
	executable(t, filepath.Join(home, "claude"))

	_, err := claudecode.FirstExecutable("", []string{"claude"})

	require.Error(t, err)
}

func TestFirstExecutableSaysWhereItLooked(t *testing.T) {
	_, err := claudecode.FirstExecutable(t.TempDir(), []string{".local/bin/claude", "/nowhere/claude"})

	require.ErrorIs(t, err, claudecode.ErrNotInstalled)
	assert.Contains(t, err.Error(), ".local/bin/claude, /nowhere/claude")
}

func TestInstalledLooksUnderTheHomeFolderFirst(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	installed := executable(t, filepath.Join(home, ".claude", "local", "claude"))

	got, err := claudecode.Installed(home)

	require.NoError(t, err)
	assert.Equal(t, installed, got)
}

// executable writes an empty executable at path, and returns path.
func executable(t *testing.T, path string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700))
	return path
}

func TestTheVariablesOfClaudeAreCopies(t *testing.T) {
	t.Parallel()
	credentials, session, quiet := claudecode.CredentialVariables(), claudecode.SessionVariables(), claudecode.QuietVariables()
	assert.Contains(t, credentials, "ANTHROPIC_API_KEY")
	assert.Contains(t, session, "CLAUDECODE")
	assert.Equal(t, "1", quiet["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"])

	credentials[0], session[0], quiet["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = "", "", "0"

	assert.Contains(t, claudecode.CredentialVariables(), "ANTHROPIC_API_KEY", "a caller changes its copy alone")
	assert.Contains(t, claudecode.SessionVariables(), "CLAUDECODE")
	assert.Equal(t, "1", claudecode.QuietVariables()["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"])
}
