package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/agent"
	modelclaude "github.com/hubloo/remember/internal/model/claudecode"
)

// minimum is the oldest Claude Code Setup installs Remember in: PostToolBatch came with 2.1.118,
// StopFailure with 2.1.78, and since 2.1.101 an event of the hooks a version does not know no
// longer makes it set the whole file of settings aside.
var minimum = version{2, 1, 118}

// defaultBinary is the claude Setup and Remove run unless told otherwise.
const defaultBinary = "claude"

// waitDelay is how long the output of claude is waited for once claude has exited or ctx is done.
const waitDelay = time.Second

// claude is the command line of Claude Code, found, which registers the MCP servers of the user in
// its configuration under a lock of its own, where Claude Code reads them.
type claude struct {
	path    string
	environ []string
	dir     string
	start   func(cmd *exec.Cmd) error
}

// find finds claude: on the PATH, or else where its installers put it under the home folder, as
// the server does. It is ErrAgentNotFound when claude is in neither. claude runs as a call of the
// server does, out of any Claude Code session and quiet, with the folders of the agent: the home
// folder, and the folder of the settings when the user moved it.
func (c *claudeCode) find() (*claude, error) {
	path, err := exec.LookPath(c.binary)
	if err != nil && c.binary == defaultBinary {
		path, err = modelclaude.Installed(c.folders.Home)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: install Claude Code %s or later: %w", agent.ErrAgentNotFound, minimum, err)
	}
	set := modelclaude.QuietVariables()
	set["HOME"] = c.folders.Home
	drop := append(modelclaude.SessionVariables(), "CLAUDE_CONFIG_DIR")
	if c.folders.Config != "" {
		set["CLAUDE_CONFIG_DIR"] = c.folders.Config
	}
	environ := slices.DeleteFunc(slices.Clone(c.environ), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		_, replaced := set[key]
		return replaced || slices.Contains(drop, key)
	})
	for _, key := range slices.Sorted(maps.Keys(set)) {
		environ = append(environ, key+"="+set[key])
	}
	return &claude{path: path, environ: environ, dir: c.folders.Home, start: c.start}, nil
}

// check refuses a Claude Code older than minimum with ErrAgentTooOld.
func (cl *claude) check(ctx context.Context) error {
	out, err := cl.run(ctx, "--version")
	if err != nil {
		return err
	}
	v, ok := parseVersion(string(out))
	if !ok {
		return fmt.Errorf("read the version of Claude Code in %q", firstLine(string(out)))
	}
	if v.less(minimum) {
		return fmt.Errorf("%w: Claude Code %s, Remember needs %s or later: run claude update", agent.ErrAgentTooOld, v, minimum)
	}
	return nil
}

// register registers an MCP server under the name of Remember for the user, in all their
// projects.
func (cl *claude) register(ctx context.Context, entry json.RawMessage) error {
	_, err := cl.run(ctx, "mcp", "add-json", "--scope", "user", serverName, string(entry))
	return err
}

// unregister removes the MCP server of the name of Remember of the user.
func (cl *claude) unregister(ctx context.Context) error {
	_, err := cl.run(ctx, "mcp", "remove", "--scope", "user", serverName)
	return err
}

// run runs claude and returns what it printed on its standard output. An error names the command
// and not its arguments: a server of the user may hold keys in its environment.
func (cl *claude) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, cl.path, args...) //nolint:gosec // claude, given its arguments as separate words
	cmd.Dir, cmd.Env, cmd.WaitDelay = cl.dir, cl.environ, waitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cl.start(cmd); err != nil {
		command := "claude " + strings.Join(args[:min(2, len(args))], " ")
		if said := firstLine(stderr.String()); said != "" {
			return nil, fmt.Errorf("%s: %w: %s", command, err, said)
		}
		return nil, fmt.Errorf("%s: %w", command, err)
	}
	return stdout.Bytes(), nil
}

// firstLine returns the first line of what a program printed, without its spaces.
func firstLine(out string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(line)
}

// version is a version of Claude Code: major, minor, patch.
type version [3]int

func (v version) String() string {
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
}

func (v version) less(other version) bool {
	return slices.Compare(v[:], other[:]) < 0
}

// parseVersion reads the version claude --version prints: "2.1.118 (Claude Code)".
func parseVersion(out string) (version, bool) {
	word, _, _ := strings.Cut(firstLine(out), " ")
	word, _, _ = strings.Cut(word, "-")
	parts := strings.Split(word, ".")
	var v version
	if len(parts) != len(v) {
		return version{}, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return version{}, false
		}
		v[i] = n
	}
	return v, true
}
