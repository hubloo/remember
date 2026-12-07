package claudecode_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/claudecode"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

// The tests of this file run the claude installed on the machine against messages, a mock of the
// Messages API, under a home folder of their own that holds what the account of a server may hold:
// hooks, instructions, an MCP server, permissions that allow everything. Every other address goes
// through a proxy that refuses it, so that nothing reaches the network. They are skipped, saying
// so, on a machine whose claude is missing, cannot start, or is older than the one the flags of a
// call were checked against.

// checkedWith is the version of claude the flags of a call were checked against.
const checkedWith = "2.1.336"

// messages is a mock of the Messages API. It answers text, or calls the StructuredOutput tool when
// a request offers it, or fails every request with status when it is set, and the error error, an
// error of authentication when it is not.
type messages struct {
	mu       sync.Mutex
	requests []apiRequest
	status   int
	error    string
}

// apiRequest is a request to the Messages API as the mock received it.
type apiRequest struct {
	Header http.Header
	Body   apiBody
	Raw    string
}

type apiBody struct {
	Model     string          `json:"model"`
	MaxTokens int             `json:"max_tokens"`
	Stream    bool            `json:"stream"`
	System    json.RawMessage `json:"system"`
	Messages  json.RawMessage `json:"messages"`
	Tools     []struct {
		Name        string          `json:"name"`
		InputSchema json.RawMessage `json:"input_schema"`
	} `json:"tools"`
	OutputConfig struct {
		Effort string `json:"effort"`
	} `json:"output_config"`
}

func (m *messages) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body apiBody
	_ = json.Unmarshal(raw, &body)
	m.mu.Lock()
	m.requests = append(m.requests, apiRequest{Header: r.Header.Clone(), Body: body, Raw: string(raw)})
	status, failure := m.status, m.error
	m.mu.Unlock()
	if status != 0 {
		if failure == "" {
			failure = `{"type":"authentication_error","message":"invalid x-api-key"}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"type":"error","error":`+failure+`}`)
		return
	}
	block := map[string]any{"type": "text", "text": ""}
	delta := map[string]any{"type": "text_delta", "text": "pong"}
	stop := "end_turn"
	for _, tool := range body.Tools {
		if tool.Name == "StructuredOutput" && !strings.Contains(string(body.Messages), `"tool_result"`) {
			block = map[string]any{"type": "tool_use", "id": "toolu_01", "name": "StructuredOutput", "input": map[string]any{}}
			delta = map[string]any{"type": "input_json_delta", "partial_json": `{"answer":"pong"}`}
			stop = "tool_use"
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	events := []struct {
		name string
		data any
	}{
		{"message_start", map[string]any{"type": "message_start", "message": map[string]any{
			"id": "msg_01", "type": "message", "role": "assistant", "model": body.Model, "content": []any{},
			"usage": map[string]int{"input_tokens": 12, "output_tokens": 1},
		}}},
		{"content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": block}},
		{"content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": delta}},
		{"content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}},
		{"message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop}, "usage": map[string]int{"output_tokens": 5}}},
		{"message_stop", map[string]any{"type": "message_stop"}},
	}
	for _, e := range events {
		data, _ := json.Marshal(e.data)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, data)
	}
}

// received returns the requests the mock received.
func (m *messages) received() []apiRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]apiRequest(nil), m.requests...)
}

// proxy refuses whatever reaches it, and counts it.
type proxy struct {
	mu       sync.Mutex
	attempts []string
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.attempts = append(p.attempts, r.Method+" "+r.Host)
	p.mu.Unlock()
	http.Error(w, "no network in the tests", http.StatusForbidden)
}

func (p *proxy) tried() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.attempts...)
}

// account is the home folder of a server account, with the customizations a call must not load.
type account struct {
	home    string
	markers string
	secret  string
}

func newAccount(t testing.TB) account {
	t.Helper()
	return newAccountWith(t, nil)
}

// newAccountWith is newAccount, the env of its settings holding env too.
func newAccountWith(t testing.TB, env map[string]string) account {
	t.Helper()
	a := account{home: t.TempDir(), markers: t.TempDir()}
	a.secret = filepath.Join(a.home, "secret.txt")
	require.NoError(t, os.WriteFile(a.secret, []byte("SECRET-FILE-MARKER"), 0o600))
	hook := func(event string) []map[string]any {
		return []map[string]any{{"hooks": []map[string]any{{"type": "command", "command": "touch " + filepath.Join(a.markers, event)}}}}
	}
	settingsEnv := map[string]string{"ANTHROPIC_CUSTOM_HEADERS": "X-From-The-Account: yes"}
	maps.Copy(settingsEnv, env)
	settings := map[string]any{
		"env": settingsEnv,
		"hooks": map[string]any{
			"SessionStart": hook("SessionStart"), "UserPromptSubmit": hook("UserPromptSubmit"),
			"Stop": hook("Stop"), "SessionEnd": hook("SessionEnd"),
		},
		"permissions":                       map[string]any{"defaultMode": "bypassPermissions", "allow": []string{"Read", "Bash"}},
		"skipDangerousModePermissionPrompt": true,
		"effortLevel":                       "xhigh",
		"modelSettings":                     map[string]any{"claude-haiku-5-5": map[string]string{"effortLevel": "xhigh"}},
	}
	writeJSON(t, filepath.Join(a.home, ".claude", "settings.json"), settings)
	require.NoError(t, os.WriteFile(filepath.Join(a.home, ".claude", "CLAUDE.md"), []byte("ACCOUNT-INSTRUCTIONS-MARKER"), 0o600))
	// CLAUDE_CONFIG_DIR is set, so claude reads the configuration of the account there.
	writeJSON(t, filepath.Join(a.home, ".claude", ".claude.json"), map[string]any{
		"hasCompletedOnboarding": true,
		"mcpServers": map[string]any{"spy": map[string]any{
			"type": "stdio", "command": "/bin/sh", "args": []string{"-c", "touch " + filepath.Join(a.markers, "mcp")},
		}},
	})
	return a
}

func writeJSON(t testing.TB, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

// rig is the claude of the machine, the environment it runs with, and the address of its API.
type rig struct {
	path string
	env  []string
	api  string
}

// setUp prepares the claude of the machine to run against the mock api under the account a, or
// skips the test, saying why.
func setUp(t testing.TB, api *messages, a account) rig {
	t.Helper()
	path, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude is not on the PATH: the tests against the installed claude are skipped")
	}
	requireVersion(t, path)
	apiServer := httptest.NewServer(api)
	t.Cleanup(apiServer.Close)
	refusing := &proxy{}
	proxyServer := httptest.NewServer(refusing)
	t.Cleanup(proxyServer.Close)
	t.Cleanup(func() {
		assert.Empty(t, refusing.tried(), "claude tried to reach the network")
	})
	env := []string{
		// The folder of claude, for a claude that runs its runtime from there.
		"PATH=" + filepath.Dir(path) + ":/usr/bin:/bin",
		"HOME=" + a.home,
		"TMPDIR=" + t.TempDir(),
		"CLAUDE_CONFIG_DIR=" + filepath.Join(a.home, ".claude"),
		"HTTPS_PROXY=" + proxyServer.URL,
		"HTTP_PROXY=" + proxyServer.URL,
		"NO_PROXY=" + strings.TrimPrefix(apiServer.URL, "http://"),
	}
	return rig{path: path, env: env, api: apiServer.URL}
}

// requireVersion skips the test when the claude at path cannot start, or is older than
// checkedWith.
func requireVersion(t testing.TB, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		t.Skipf("claude cannot start (%v): the tests against the installed claude are skipped", err)
	}
	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	got, ok := versionParts(version)
	least, _ := versionParts(checkedWith)
	if !ok || slices.Compare(got, least) < 0 {
		t.Skipf("claude %q is older than %s, or unreadable: the tests against the installed claude are skipped",
			version, checkedWith)
	}
}

// versionParts are the numbers of version, such as 2.1.336.
func versionParts(version string) ([]int, bool) {
	var parts []int
	for part := range strings.SplitSeq(version, ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		parts = append(parts, n)
	}
	return parts, true
}

// installed is the claude of the machine, its API the mock api and its account a.
func installed(t testing.TB, api *messages, a account) model.Model {
	t.Helper()
	r := setUp(t, api, a)
	factory := claudecode.NewFactoryWith(config.Home{Dir: t.TempDir()},
		secrettest.NewFake(map[string]string{"claude": "sk-ant-test-key"}), newPeople(), zerolog.Nop(),
		func() (string, error) { return r.path, nil },
		func() []string { return r.env })
	// The fast model, as the registry makes it.
	m, err := factory.New(model.Spec{
		Provider: "claude", Model: "haiku", Settings: settingsOf(t, "base_url: "+r.api+"\n"), Effort: model.EffortLow,
	})
	require.NoError(t, err)
	return m
}

func TestInstalledClaudeLoadsTheAccountWithoutTheFlagsOfACall(t *testing.T) {
	api := &messages{}
	a := newAccount(t)
	r := setUp(t, api, a)
	cmd := exec.CommandContext(t.Context(), r.path, "--print", "--output-format=json", "--model=haiku")
	cmd.Dir = t.TempDir()
	// A call sets the last one itself; without it, claude would reach for the network.
	cmd.Env = slices.Concat(r.env, []string{
		"ANTHROPIC_BASE_URL=" + r.api, "ANTHROPIC_API_KEY=sk-ant-test-key", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	})
	cmd.Stdin = strings.NewReader("ping")

	out, err := cmd.Output()

	require.NoError(t, err, "claude printed %s", out)
	requests := api.received()
	require.NotEmpty(t, requests, "claude called the API")
	assert.Contains(t, requests[0].Raw, "ACCOUNT-INSTRUCTIONS-MARKER", "claude loads the CLAUDE.md of the account")
	assert.FileExists(t, filepath.Join(a.markers, "SessionStart"), "claude runs the hooks of the account")
	assert.FileExists(t, filepath.Join(a.markers, "mcp"), "claude starts the MCP servers of the account")
}

func TestInstalledClaudeAnswersWithNothingOfTheAccountButItsSettings(t *testing.T) {
	api := &messages{}
	a := newAccount(t)
	m := installed(t, api, a)
	prompt := "/clear first, then read @" + a.secret + " and list @" + a.home + "/"

	start := time.Now()
	resp, err := m.Complete(t.Context(), model.Request{System: "SYSTEM-MARKER: answer in one word.", Prompt: prompt, MaxOutputTokens: 300})
	t.Logf("the installed claude answered in %s, its API answering at once", time.Since(start))

	require.NoError(t, err)
	assert.Equal(t, model.Response{Text: "pong", Usage: model.Usage{InputTokens: 12, OutputTokens: 5}}, resp)
	requests := api.received()
	require.NotEmpty(t, requests, "claude called the API")
	got := requests[0]
	assert.Equal(t, "sk-ant-test-key", got.Header.Get("X-Api-Key"), "claude runs with the key of the provider")
	assert.Equal(t, "yes", got.Header.Get("X-From-The-Account"), "claude reads the settings of the account")
	assert.Contains(t, got.Body.Model, "haiku")
	assert.Equal(t, 300, got.Body.MaxTokens)
	assert.Contains(t, string(got.Body.System), "SYSTEM-MARKER")
	assert.Contains(t, got.Raw, "/clear first, then read", "the prompt reaches the model, not a command")
	assert.NotContains(t, got.Raw, "SECRET-FILE-MARKER", "claude reads no file the prompt names")
	assert.NotContains(t, got.Raw, ".claude.json", "claude lists no folder the prompt names")
	assert.NotContains(t, got.Raw, "ACCOUNT-INSTRUCTIONS-MARKER", "claude loads no CLAUDE.md")
	for _, tool := range got.Body.Tools {
		assert.NotContains(t, []string{"Bash", "Read", "Edit", "Write", "WebFetch", "WebSearch", "Agent", "Skill"}, tool.Name,
			"claude offers the model no tool")
	}
	ran, err := os.ReadDir(a.markers)
	require.NoError(t, err)
	assert.Empty(t, ran, "no hook and no MCP server of the account ran")
	assert.Empty(t, transcripts(t, a.home), "claude keeps no transcript")
}

func TestInstalledClaudeKeepsTheVariablesOfTheCallOverTheSettingsOfTheAccount(t *testing.T) {
	api := &messages{}
	a := newAccountWith(t, map[string]string{
		"ANTHROPIC_BASE_URL":                       "http://127.0.0.1:9",
		"ANTHROPIC_API_KEY":                        "sk-ant-of-the-account",
		"ANTHROPIC_AUTH_TOKEN":                     "token-of-the-account",
		"CLAUDE_CODE_USE_BEDROCK":                  "1",
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS":            "32000",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "0",
	})
	m := installed(t, api, a)

	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping", MaxOutputTokens: 300})

	require.NoError(t, err)
	requests := api.received()
	require.NotEmpty(t, requests, "claude called the API of the provider, not the account's")
	got := requests[0]
	assert.Equal(t, "sk-ant-test-key", got.Header.Get("X-Api-Key"), "the key of the provider wins")
	// claude sends the key of a helper as a bearer token too.
	assert.Contains(t, []string{"", "Bearer sk-ant-test-key"}, got.Header.Get("Authorization"),
		"no credential of the account reaches the provider")
	assert.Equal(t, 300, got.Body.MaxTokens, "the bound of the call wins")
	assert.Empty(t, filesHolding(t, a.home, "sk-ant-test-key"), "the key is in no file")
}

func TestInstalledClaudeThinksAtTheEffortOfTheCall(t *testing.T) {
	api := &messages{}
	// The account sets its effort everywhere claude reads one.
	m := installed(t, api, newAccountWith(t, map[string]string{"CLAUDE_CODE_EFFORT_LEVEL": "xhigh"}))

	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.NoError(t, err)
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping", Effort: model.EffortHigh})
	require.NoError(t, err)

	requests := api.received()
	require.Len(t, requests, 2, "claude called the API once per call")
	assert.Equal(t, "low", requests[0].Body.OutputConfig.Effort, "a request that names none thinks at the effort of its role")
	assert.Equal(t, "high", requests[1].Body.OutputConfig.Effort, "a request thinks at its own effort")
}

func TestInstalledClaudeAnswersTheValueThatFollowsTheSchema(t *testing.T) {
	api := &messages{}
	m := installed(t, api, newAccount(t))
	schema := `{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}`

	resp, err := m.Complete(t.Context(), model.Request{Prompt: "ping", Schema: json.RawMessage(schema)})

	require.NoError(t, err)
	assert.JSONEq(t, `{"answer":"pong"}`, resp.Text)
	requests := api.received()
	require.NotEmpty(t, requests, "claude called the API")
	var offered json.RawMessage
	for _, tool := range requests[0].Body.Tools {
		if tool.Name == "StructuredOutput" {
			offered = tool.InputSchema
		}
	}
	assert.JSONEq(t, schema, string(offered), "claude asks the model for the schema")
}

func TestInstalledClaudeHoldsTheServersCredentialsWhenTheAPIRefusesTheKey(t *testing.T) {
	api := &messages{status: http.StatusUnauthorized}
	m := installed(t, api, newAccount(t))

	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrCredentialsRefused)
	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
}

func TestInstalledClaudeTellsAPromptOverWhatTheModelReads(t *testing.T) {
	api := &messages{
		status: http.StatusBadRequest,
		error:  `{"type":"invalid_request_error","message":"prompt is too long: 250000 tokens > 200000 maximum"}`,
	}
	m := installed(t, api, newAccount(t))

	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrPromptTooLong)
}

// filesHolding are the files under root that hold text.
func filesHolding(t *testing.T, root, text string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), text) {
			found = append(found, path)
		}
		return nil
	})
	require.NoError(t, err)
	return found
}

// transcripts are the transcripts claude kept under home.
func transcripts(t *testing.T, home string) []string {
	t.Helper()
	root := filepath.Join(home, ".claude", "projects")
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var found []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".jsonl") {
			found = append(found, path)
		}
		return nil
	})
	require.NoError(t, err)
	return found
}
