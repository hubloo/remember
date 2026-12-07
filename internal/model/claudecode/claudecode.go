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
// URL in plain http to another machine than this one is refused, MODEL_CREDENTIALS_UNAVAILABLE:
// the key would travel in clear.
//
// # Credentials
//
// A call for the work of a person who gave the server their own credentials runs with those
// (credential.Source), and never with the server's own; the others run with the server's. A
// failure of the credentials a call runs with, a refusal of the provider, a model the API does not
// know, an API out of reach, is MODEL_CREDENTIALS_UNAVAILABLE, never MODEL_UNAVAILABLE: it holds
// only the work that runs with them. So is a call with the credentials of a person that gets no
// answer within its timeout, with MODEL_TIMEOUT: an API of theirs that hangs would hold the places
// of the model the work of the others waits for. The failures of the credentials of a person are
// recorded on their row, and the calls with them fail at once, without running claude, until their
// hold is over; the failures of the server's own are kept by a gate of the model, in memory, which
// holds its calls with them alike. The failure of a call that began before the last failure is not
// counted. A key of the provider that does not open under the key of the server fails the calls
// with the server's credentials alike, without running claude. MODEL_UNAVAILABLE is left for what
// fails every call: claude missing or too old, credentials or keys that cannot be read.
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
	"github.com/hubloo/remember/internal/credential"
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
	creds   credential.Source
	log     zerolog.Logger
	locate  func() (string, error)
	environ func() []string
	now     func() time.Time
}

// NewFactory returns the Factory of the type claude-code, whose calls run under the home folder of
// Remember. Its models look for claude, read the key of their provider and the credentials of the
// person of the request at each call, so that installing claude, setting a key or giving
// credentials takes effect without a restart.
func NewFactory(home config.Home, keys secret.Reader, creds credential.Source, log zerolog.Logger) model.Factory {
	return &factory{dir: callsDir(home), keys: keys, creds: creds, log: log, locate: locate, environ: kitconfig.Environ, now: time.Now}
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
		creds:   f.creds,
		log:     f.log.With().Str("provider", spec.Provider).Str("model", spec.Model).Logger(),
		locate:  f.locate,
		environ: f.environ,
		now:     f.now,
		gate:    &gate{},
	}, nil
}

type claudeCode struct {
	dir     string
	spec    model.Spec
	baseURL string
	// inClear tells that baseURL is plain http to another machine, where a key must never go.
	inClear bool
	keys    secret.Reader
	creds   credential.Source
	log     zerolog.Logger
	locate  func() (string, error)
	environ func() []string
	now     func() time.Time
	// gate holds the calls with the server's own credentials once they failed.
	gate *gate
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
	// A failure of the credentials of the call says more than the end of its context.
	if err != nil && call.Err() != nil && !errors.Is(err, model.ErrCredentialsUnavailable) {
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
	began := c.now()
	path, err := c.locate()
	if err != nil {
		return model.Response{}, fmt.Errorf("%w: claude is not installed: %w", model.ErrUnavailable, err)
	}
	own, err := c.own(ctx, req.Person)
	if err != nil {
		return model.Response{}, err
	}
	var key string
	if own == nil {
		if key, err = c.serverKey(ctx); err != nil {
			return model.Response{}, err
		}
	}
	server := fingerprintOf(key)
	if own == nil {
		if why, at, held := c.gate.held(server, c.now()); held {
			return model.Response{}, heldFor("the server's credentials", why, at)
		}
	}
	env, settings := c.environment(req, own, key)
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
	if own != nil && err != nil && errors.Is(context.Cause(ctx), model.ErrTimeout) {
		// An API of the person that hangs would hold, at each call, a place of the model the work of
		// the others waits for.
		err := &failing{why: credential.FailureTimeout, err: credentialsFailed(credential.FailureTimeout,
			fmt.Errorf("%w: claude gave no answer within %s with the credentials of the person", model.ErrTimeout, req.CallTimeout()))}
		c.heard(ctx, req.Person, *own, err)
		return model.Response{}, err
	}
	if err != nil {
		if _, exited := errors.AsType[*exec.ExitError](err); !exited {
			return model.Response{}, fmt.Errorf("%w: run claude: %w", model.ErrUnavailable, err)
		}
	}
	resp, err := interpret(stdout.Bytes(), stderr.bytes, req.Schema != nil, own != nil)
	if own != nil {
		c.heard(ctx, req.Person, *own, err)
	} else {
		c.serverHeard(server, began, err)
	}
	return resp, err
}

// serverKey returns the key of the provider, empty for none, with which a call for the work of a
// person without credentials of their own runs. Keys that cannot be read, the key of the server or
// the files that hold them, fail every such call, MODEL_UNAVAILABLE; a key that does not open
// under the key of the server, or that the base URL of the provider would carry in clear, fails
// them as a failure of the server's credentials, which holds only the work that runs with them.
func (c *claudeCode) serverKey(ctx context.Context) (string, error) {
	key, ok, err := c.keys.Key(ctx, c.spec.Provider)
	switch {
	case errors.Is(err, secret.ErrUnsealable):
		return "", fmt.Errorf("%w: the key of the provider %q does not open under the key of the server: "+
			"give it again: %w", model.ErrCredentialsUnavailable, c.spec.Provider, err)
	case err != nil:
		return "", fmt.Errorf("%w: read the key of the provider %q: %w", model.ErrUnavailable, c.spec.Provider, err)
	case !ok || key == "":
		return "", nil
	case c.inClear:
		return "", fmt.Errorf("%w: the provider %q has a key and a base URL in plain http off this machine, "+
			"where the key would travel in clear: give it an https base URL", model.ErrCredentialsUnavailable, c.spec.Provider)
	}
	return key, nil
}

// heldFor returns the failure of a call with the credentials whose names, held since they failed
// at at for why: claude does not run.
func heldFor(whose string, why credential.Failure, at time.Time) error {
	return credentialsFailed(why, fmt.Errorf("%s failed at %s (%s), and are not tried again yet", whose, at.Format(time.RFC3339), why))
}

// serverHeard tells the gate what came of a call with the server's credentials whose key has the
// fingerprint key, which began at began and ended with err: a failure of the credentials holds the
// calls with them, an answer opens the gate.
func (c *claudeCode) serverHeard(key fingerprint, began time.Time, err error) {
	if why, ok := failureOf(err); ok {
		if until, counted := c.gate.failed(key, why, began, c.now()); counted {
			c.log.Warn().Str("failure", string(why)).Time("until", until).
				Msg("the server's credentials failed: the work that runs with them waits")
		}
		return
	}
	if err == nil {
		c.gate.worked(key)
	}
}

// own returns the credentials the person gave for claude, nil when they gave none, and fails
// without running claude when the credentials cannot be run: they failed lately, they do not open,
// or their base URL leads to the server's own networks or does not resolve, each recorded as a
// failure of theirs.
func (c *claudeCode) own(ctx context.Context, person int64) (*credential.Kept, error) {
	kept, found, err := c.creds.For(ctx, person, credential.ClaudeCode)
	switch {
	case errors.Is(err, secret.ErrUnsealable):
		err = &failing{why: credential.FailureUnsealable, err: fmt.Errorf("%w: the credentials of the person do not open "+
			"under the key of the server, they must give them again: %w", model.ErrCredentialsUnavailable, err)}
		c.heard(ctx, person, kept, err)
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("%w: read the credentials of the person: %w", model.ErrUnavailable, err)
	case !found:
		return nil, nil
	case kept.Held:
		return nil, heldFor("the credentials of the person", kept.Failure, kept.FailedAt)
	}
	// The host of the base URL may resolve elsewhere since the person gave it.
	if err := c.creds.Check(ctx, kept); err != nil {
		why := credential.FailureBaseURLRefused
		if errors.Is(err, credential.ErrBaseURLUnresolved) {
			why = credential.FailureUnresolved
		}
		err = &failing{why: why, err: fmt.Errorf("%w: %w", model.ErrCredentialsUnavailable, err)}
		c.heard(ctx, person, kept, err)
		return nil, err
	}
	return &kept, nil
}

// heard tells the source of the credentials what came of own, the credentials of person a call ran
// with or meant to, which ended with err: a failure of the credentials holds the work of the person,
// an answer forgets the failures before. A failure to record is logged, the end of the call kept.
func (c *claudeCode) heard(ctx context.Context, person int64, own credential.Kept, err error) {
	// The call may have ended with its context; what came of it stays true.
	ctx = context.WithoutCancel(ctx)
	if why, ok := failureOf(err); ok {
		if err := c.creds.Failed(ctx, person, credential.ClaudeCode, own, why); err != nil {
			c.log.Warn().Err(err).Int64("person", person).Msg("record a failure of the credentials of a person")
		}
		return
	}
	if err == nil && !own.FailedAt.IsZero() {
		if err := c.creds.Worked(ctx, person, credential.ClaudeCode, own); err != nil {
			c.log.Warn().Err(err).Int64("person", person).Msg("forget the failures of the credentials of a person")
		}
	}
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
