// Package claudecode runs the models of the providers of type claude-code: each call runs the
// claude command of the server's account in print mode, under its login and its settings, the
// prompt on its input and the answer read from its JSON result.
//
// A call loads nothing the account added to Claude Code, nor anything of a folder: the hooks of
// Remember would record each call as a session of its own, without end, and an instruction file,
// a plugin or an MCP server would change the answers. claude runs in server/model/work under the
// home folder of Remember, an empty folder every call shares, so that the account of the server
// keeps one folder of claude's projects rather than one per call, with
//
//   - --safe-mode: no CLAUDE.md, memory, skills, plugins, hooks, MCP servers, agents or output
//     styles, while the login, the settings and the choice of a model work as usual;
//   - --setting-sources=user: the settings of the account, which may hold its base URL or the
//     helper of its key, and none of a folder;
//   - --settings: no hook, should safe mode let one through, the permissions below, and the
//     variables of the call;
//   - --strict-mcp-config, without a configuration: no MCP server;
//   - --tools=: no tool, the model only answers;
//   - --disable-slash-commands and --no-session-persistence: no command, no transcript kept.
//
// REMEMBER_INTERNAL=1 in its environment has the hooks of Remember exit at once, should one still
// run, such as a hook a managed policy imposes.
//
// The prompt holds what a session holds, on which claude must never act. A path after an @ would
// have claude read the file, or list the folder, into the request, tools or not: the settings of
// the call deny reading, writing, running and fetching. A prompt that starts with a slash would run
// a command of claude rather than reach the model: it is sent after a line break.
//
// The process gets the environment of the server, without the variables of a Claude Code session
// the server may run in (CLAUDECODE, CLAUDE_CODE_ENTRYPOINT, CLAUDE_CODE_SSE_PORT), plus
// ANTHROPIC_BASE_URL when the provider has a base URL, CLAUDE_CODE_MAX_OUTPUT_TOKENS for the bound
// of the answer and CLAUDE_CODE_MAX_RETRIES for its retries. Each of them is in the env of
// --settings too: Claude Code lays the env of the account's settings over its environment, and the
// env of --settings over the account's, so that the account cannot change what a call sets.
//
// The key of the provider, when it has one, is in REMEMBER_MODEL_KEY alone, which the apiKeyHelper
// of --settings prints: claude sends it as X-Api-Key and as a bearer token. The env of --settings
// empties ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN and CLAUDE_CODE_OAUTH_TOKEN, and turns off
// CLAUDE_CODE_USE_BEDROCK, CLAUDE_CODE_USE_VERTEX and CLAUDE_CODE_USE_FOUNDRY, which are removed
// from the environment too: neither the server's environment nor the account's settings can put
// another credential or another provider in its place. Without a key, claude runs under the login
// and the credentials of the account. The key is never in the arguments of claude, which other
// accounts of the machine can read, nor in a file; the instructions are in a file only the owner
// of the server reads, removed after the call, for the same reason. A call with a key and a base
// URL in plain http to another machine than this one is refused, MODEL_UNAVAILABLE: the key would
// travel in clear.
//
// The effort of the request, or the effort of the spec of the model when the request names none,
// is the effortLevel of --settings and CLAUDE_CODE_EFFORT_LEVEL, in the environment and in the env
// of --settings. claude takes an effort from the account too, from its settings, per model, or
// from that variable, which wins over any effortLevel: a call thinks as hard as its work is worth,
// whatever the account likes. A maxEffortLevel of the account, which only ever lowers the effort,
// still applies.
//
// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 and CLAUDE_CODE_ENABLE_TELEMETRY=0 replace what the
// server's environment says: without them, each call would also reach the services of Anthropic
// for updates, metrics and reports of errors, which a server whose provider is a gateway of its
// own, or that runs where nothing else may be reached, must never do.
//
// # Start-up
//
// Each call starts claude, a fraction of a second next to the answer of the model, which takes
// seconds; BenchmarkFakeClaude and BenchmarkInstalledClaude measure it. The recall pays it twice,
// for the fast model then the strong one. Should it matter, keep one spare claude per role,
// instructions and schema, started ahead in streaming input mode (--input-format=stream-json
// --output-format=stream-json --verbose) and given exactly one request, then closed: a process
// that answered several requests would carry each into the context of the next, whoever they came
// from. The spare is replaced once used, stopped with the server, and started again when the key
// of its provider changes, which it read when it started. Until the recall is measured end to end,
// a claude per call is the simpler and the safer.
package claudecode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/secret"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

// Type is the type of provider the package runs, as the configuration names it.
const Type = "claude-code"

// waitDelay bounds the wait for the output of claude once it is stopped, should a process outside
// its group hold it open.
const waitDelay = 5 * time.Second

// stderrSize bounds what is kept of the errors claude prints, which only tell an option it does
// not know.
const stderrSize = 4 << 10

type factory struct {
	dir     string
	keys    secret.Reader
	log     zerolog.Logger
	locate  func() (string, error)
	environ func() []string
}

// NewFactory returns the Factory of the type claude-code, whose calls run under the home folder of
// Remember. Its models look for claude and read the key of their provider at each call, so that
// installing claude or setting a key takes effect without a restart.
func NewFactory(home config.Home, keys secret.Reader, log zerolog.Logger) model.Factory {
	return &factory{dir: callsDir(home), keys: keys, log: log, locate: locate, environ: kitconfig.Environ}
}

// callsDir is the folder of the calls under home: work, the empty folder claude runs in, and the
// instructions of the calls that run.
func callsDir(home config.Home) string {
	return filepath.Join(home.ServerDir(), "model")
}

func (f *factory) Type() string { return Type }

// providerSettings are the settings of a provider of type claude-code in the configuration.
type providerSettings struct {
	// BaseURL is the address of the API claude calls; empty, the one the settings of Claude Code
	// give.
	BaseURL string `yaml:"base_url"`
}

func (f *factory) New(spec model.Spec) (model.Model, error) {
	if spec.Model == "" {
		return nil, fmt.Errorf("%w: the provider %q is given no model", model.ErrInvalidConfig, spec.Provider)
	}
	if _, known := efforts[spec.Effort]; spec.Effort != "" && !known {
		return nil, fmt.Errorf("%w: the model %q of the provider %q is given the effort %q, which claude does not run",
			model.ErrInvalidConfig, spec.Model, spec.Provider, spec.Effort)
	}
	var settings providerSettings
	if err := spec.Settings.Decode(&settings); err != nil {
		return nil, fmt.Errorf("%w: the settings of the provider %q: %w", model.ErrInvalidConfig, spec.Provider, err)
	}
	if settings.BaseURL != "" {
		u, err := url.Parse(settings.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("%w: the base URL of the provider %q is not an http or https URL",
				model.ErrInvalidConfig, spec.Provider)
		}
	}
	return &claudeCode{
		dir:     f.dir,
		spec:    spec,
		baseURL: settings.BaseURL,
		inClear: inClear(settings.BaseURL),
		keys:    f.keys,
		log:     f.log.With().Str("provider", spec.Provider).Str("model", spec.Model).Logger(),
		locate:  f.locate,
		environ: f.environ,
	}, nil
}

type claudeCode struct {
	dir     string
	spec    model.Spec
	baseURL string
	// inClear tells that baseURL is plain http to another machine, where a key must never go.
	inClear bool
	keys    secret.Reader
	log     zerolog.Logger
	locate  func() (string, error)
	environ func() []string
}

// inClear tells whether baseURL is plain http to a host off the loopback, which would read a key
// sent to it in clear, as would any machine on the way.
func inClear(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

func (c *claudeCode) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	if err := req.Validate(); err != nil {
		return model.Response{}, err
	}
	timeout := req.CallTimeout()
	call, cancel := context.WithTimeoutCause(ctx, timeout, model.ErrTimeout)
	defer cancel()
	start := time.Now()
	resp, err := c.run(call, req)
	if err != nil && call.Err() != nil {
		resp = model.Response{}
		if cause := context.Cause(call); errors.Is(cause, model.ErrTimeout) {
			err = fmt.Errorf("%w: claude gave no answer within %s", model.ErrTimeout, timeout)
		} else {
			err = fmt.Errorf("run claude: %w", cause)
		}
	}
	c.log.Debug().Err(err).Dur("took", time.Since(start)).
		Int("input_tokens", resp.Usage.InputTokens).Int("output_tokens", resp.Usage.OutputTokens).
		Msg("model call")
	return resp, err
}

// run runs claude once for req, in the folder of the calls.
func (c *claudeCode) run(ctx context.Context, req model.Request) (model.Response, error) {
	path, err := c.locate()
	if err != nil {
		return model.Response{}, fmt.Errorf("%w: claude is not installed: %w", model.ErrUnavailable, err)
	}
	env, settings, err := c.environment(ctx, req)
	if err != nil {
		return model.Response{}, err
	}
	work := filepath.Join(c.dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return model.Response{}, fmt.Errorf("%w: make the folder of the calls: %w", model.ErrFailed, err)
	}
	system, err := writeInstructions(c.dir, req.System)
	if err != nil {
		return model.Response{}, err
	}
	defer func() { _ = os.Remove(system) }()

	var stdout bytes.Buffer
	stderr := &capped{size: stderrSize}
	cmd := exec.CommandContext(ctx, path, arguments(c.spec.Model, system, settings, req.Schema)...) //nolint:gosec // the claude the server found, with the arguments it builds
	cmd.Dir = work
	cmd.Env = env
	cmd.Stdin = strings.NewReader(input(req.Prompt))
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	stopTogether(cmd)
	err = cmd.Run()
	stopLeftovers(cmd)
	if err != nil {
		if _, exited := errors.AsType[*exec.ExitError](err); !exited {
			return model.Response{}, fmt.Errorf("%w: run claude: %w", model.ErrUnavailable, err)
		}
	}
	return interpret(stdout.Bytes(), stderr.bytes, req.Schema != nil)
}

// writeInstructions writes the instructions of a call into a file of dir that only the owner of
// the server reads, and returns its path.
func writeInstructions(dir, system string) (string, error) {
	f, err := os.CreateTemp(dir, "system-*.md")
	if err != nil {
		return "", fmt.Errorf("%w: write the instructions: %w", model.ErrFailed, err)
	}
	_, err = f.WriteString(system)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("%w: write the instructions: %w", model.ErrFailed, err)
	}
	return f.Name(), nil
}
