package claudecode_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/claudecode"
	"github.com/hubloo/remember/internal/secret"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

// fakeClaude is the claude of testdata, recording into a folder of its own for one test.
type fakeClaude struct {
	t    testing.TB
	dir  string
	path string
}

func newFakeClaude(t testing.TB) *fakeClaude {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", "claude"))
	require.NoError(t, err)
	return &fakeClaude{t: t, dir: t.TempDir(), path: path}
}

func (f *fakeClaude) write(name, content string) {
	f.t.Helper()
	require.NoError(f.t, os.WriteFile(filepath.Join(f.dir, name), []byte(content), 0o600))
}

// print has claude print stdout and exit with code.
func (f *fakeClaude) print(stdout string, code int) {
	f.t.Helper()
	f.write("stdout", stdout)
	f.write("code", strconv.Itoa(code))
}

// printResult has claude print the result r, and exit with 1 when it is an error, as claude does.
func (f *fakeClaude) printResult(r map[string]any) {
	f.t.Helper()
	r["type"] = "result"
	if _, ok := r["subtype"]; !ok {
		r["subtype"] = "success"
	}
	out, err := json.Marshal(r)
	require.NoError(f.t, err)
	code := 0
	if isError, _ := r["is_error"].(bool); isError {
		code = 1
	}
	f.print(string(out), code)
}

// succeed has claude answer text with usage; a text that is a JSON object is the structured output
// too.
func (f *fakeClaude) succeed(text string, u model.Usage) {
	f.t.Helper()
	r := map[string]any{
		"is_error":    false,
		"result":      text,
		"stop_reason": "end_turn",
		"usage": map[string]int{
			"input_tokens":                u.InputTokens,
			"output_tokens":               u.OutputTokens,
			"cache_read_input_tokens":     u.CacheReadTokens,
			"cache_creation_input_tokens": u.CacheWriteTokens,
		},
	}
	if strings.HasPrefix(text, "{") && json.Valid([]byte(text)) {
		r["structured_output"] = json.RawMessage(text)
	}
	f.printResult(r)
}

// hang has claude, and a child of its own, wait without end.
func (f *fakeClaude) hang() {
	f.t.Helper()
	f.write("hang", "")
}

// linger has claude leave a child running as it exits.
func (f *fakeClaude) linger() {
	f.t.Helper()
	f.write("linger", "")
}

// child is the process id of the child claude started.
func (f *fakeClaude) child() int {
	f.t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(f.read("child")))
	require.NoError(f.t, err)
	return pid
}

// ran tells whether claude ran.
func (f *fakeClaude) ran() bool {
	_, err := os.Stat(filepath.Join(f.dir, "ran"))
	return err == nil
}

// forgetRun forgets that claude ran, so that ran tells whether it runs again.
func (f *fakeClaude) forgetRun() {
	f.t.Helper()
	require.NoError(f.t, os.Remove(filepath.Join(f.dir, "ran")))
}

// read returns what claude recorded under name.
func (f *fakeClaude) read(name string) string {
	f.t.Helper()
	out, err := os.ReadFile(filepath.Join(f.dir, name))
	require.NoError(f.t, err)
	return string(out)
}

// args are the arguments claude ran with.
func (f *fakeClaude) args() []string {
	f.t.Helper()
	return strings.Split(strings.TrimSuffix(f.read("args"), "\n"), "\n")
}

// givenSettings are the settings claude was given with --settings.
type givenSettings struct {
	DisableAllHooks bool `json:"disableAllHooks"`
	Permissions     struct {
		Deny []string `json:"deny"`
	} `json:"permissions"`
	EffortLevel  string            `json:"effortLevel"`
	APIKeyHelper string            `json:"apiKeyHelper"`
	Env          map[string]string `json:"env"`
}

// settings are the settings claude ran with.
func (f *fakeClaude) settings() givenSettings {
	f.t.Helper()
	var s givenSettings
	for _, arg := range f.args() {
		if value, ok := strings.CutPrefix(arg, "--settings="); ok {
			require.NoError(f.t, json.Unmarshal([]byte(value), &s))
			return s
		}
	}
	require.FailNow(f.t, "claude ran without --settings")
	return s
}

// env is the environment claude ran with.
func (f *fakeClaude) env() map[string]string {
	f.t.Helper()
	env := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSuffix(f.read("env"), "\n"), "\n") {
		name, value, _ := strings.Cut(line, "=")
		env[name] = value
	}
	return env
}

// serverEnv is the environment of the server in the tests: what the script needs, and a setting
// of the server's own.
func serverEnv(t testing.TB, more ...string) []string {
	t.Helper()
	return append([]string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "SERVER_SETTING=kept"}, more...)
}

// newModel returns the model of spec, running the fake claude f with the keys k and the
// environment env, under a home folder of its own, for people who gave no credentials.
func newModel(t testing.TB, f *fakeClaude, spec model.Spec, k secret.Reader, env []string) model.Model {
	t.Helper()
	return newModelIn(t, config.Home{Dir: t.TempDir()}, f, spec, k, env)
}

// newModelIn is newModel under the home folder home.
func newModelIn(t testing.TB, home config.Home, f *fakeClaude, spec model.Spec, k secret.Reader, env []string) model.Model {
	t.Helper()
	return newModelOf(t, home, f, spec, k, newPeople(), env)
}

// newModelFor is newModel for the people of p.
func newModelFor(t testing.TB, f *fakeClaude, spec model.Spec, k secret.Reader, p *people, env []string) model.Model {
	t.Helper()
	return newModelOf(t, config.Home{Dir: t.TempDir()}, f, spec, k, p, env)
}

func newModelOf(t testing.TB, home config.Home, f *fakeClaude, spec model.Spec, k secret.Reader, p *people, env []string) model.Model {
	t.Helper()
	env = append(env, "FAKE_CLAUDE_DIR="+f.dir)
	factory := claudecode.NewFactoryWith(home, k, p, zerolog.Nop(),
		func() (string, error) { return f.path, nil },
		func() []string { return env })
	m, err := factory.New(spec)
	require.NoError(t, err)
	return m
}

// people is the credential.Source of the tests: the credentials each person gave for claude-code,
// and what the model told of them.
type people struct {
	mu    sync.Mutex
	kept  map[int64]credential.Kept
	err   error
	asked []string
	// failed are the failures the model told, and worked the people whose credentials it told
	// worked.
	failed []told
	worked []int64
	// failure is what Failed and Worked return, and unfit what Check returns.
	failure, unfit error
	// checked are the base URLs Check was asked of.
	checked []string
}

// told is a failure the model told of the credentials of a person.
type told struct {
	person int64
	why    credential.Failure
}

func newPeople() *people {
	return &people{kept: map[int64]credential.Kept{}}
}

// give has somebody hold k.
func (p *people) give(k credential.Kept) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.kept[somebody] = k
}

func (p *people) For(_ context.Context, person int64, agent string) (credential.Kept, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, agent)
	k, ok := p.kept[person]
	if p.err != nil {
		return k, ok, p.err
	}
	return k, ok, nil
}

func (p *people) Failed(_ context.Context, person int64, _ string, _ credential.Kept, why credential.Failure) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failed = append(p.failed, told{person: person, why: why})
	return p.failure
}

func (p *people) Worked(_ context.Context, person int64, _ string, _ credential.Kept) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.worked = append(p.worked, person)
	return p.failure
}

func (p *people) Check(_ context.Context, k credential.Kept) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checked = append(p.checked, k.BaseURL)
	return p.unfit
}

// told returns the failures the model told, and the people whose credentials it told worked.
func (p *people) told() (failed []told, worked []int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.failed), slices.Clone(p.worked)
}

// haiku is the spec of the fast model of the documentation.
var haiku = model.Spec{Provider: "claude", Model: "haiku"}

// settingsOf are the settings of a provider as a configuration file writes them.
func settingsOf(t testing.TB, yaml string) kitconfig.Settings {
	t.Helper()
	s, err := kitconfig.Parse[kitconfig.Settings]([]byte(yaml))
	require.NoError(t, err)
	return s
}
