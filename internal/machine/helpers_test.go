package machine_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/machine"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// result is what a command printed, and the code it exited with.
type result struct {
	code        int
	out, errOut string
}

// run runs the program with the commands of a machine, the agents being Claude Code alone unless
// given, which runs a fake claude.
func run(t *testing.T, args []string, agents ...agent.New) result {
	t.Helper()
	return runWith(t, nil, args, agents...)
}

// runWith runs the program with stdin as its input.
func runWith(t *testing.T, stdin *bytes.Buffer, args []string, agents ...agent.New) result {
	t.Helper()
	return runDeps(t, stdin, args, deps(t, agents...))
}

// program is the path the tests give for the remember that runs, which setup plugs into the agent.
const program = "/opt/remember/bin/remember"

// deps are the agents, Claude Code alone, which runs a fake claude, unless given, and program.
func deps(t *testing.T, agents ...agent.New) machine.Deps {
	t.Helper()
	if len(agents) == 0 {
		agents = []agent.New{claudeCode(t, supported)}
	}
	return machine.Deps{Agents: agents, Executable: func() (string, error) { return program, nil }}
}

// runDeps runs the program with the commands of a machine of deps, and stdin as its input.
func runDeps(t *testing.T, stdin *bytes.Buffer, args []string, deps machine.Deps) result {
	t.Helper()
	root := cli.Program{Name: "remember", Commands: machine.Commands(deps)}.Command()
	if stdin != nil {
		root.SetIn(stdin)
	}
	var out, errOut bytes.Buffer
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&errOut)
	err := root.ExecuteContext(t.Context())
	if err != nil {
		errOut.WriteString("remember: " + err.Error() + "\n")
	}
	return result{code: cli.Code(err), out: out.String(), errOut: errOut.String()}
}

// homes gives the test a home folder of the user and a home folder of Remember of its own, short
// enough for a Unix socket, and returns the second. The settings of Claude Code are those of the
// home folder of the test, whatever folder the one who runs the tests moved theirs to.
func homes(t *testing.T) config.Home {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	dir, err := os.MkdirTemp("/tmp", "rem")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := config.Home{Dir: filepath.Join(dir, "home")}
	t.Setenv("REMEMBER_HOME", home.Dir)
	return home
}

// execute runs the program with Claude Code, which runs a fake claude, its answer written to out,
// and returns its code.
func execute(t *testing.T, args []string, out io.Writer) int {
	t.Helper()
	p := cli.Program{Name: "remember", Commands: machine.Commands(deps(t))}
	return p.Execute(t.Context(), args, out, io.Discard)
}

// supported is a version of Claude Code Remember plugs into.
const supported = "2.1.120"

// fakeClaude is a claude of the version in place of its %[1]s: it registers and removes the MCP
// server of Remember in the configuration Claude Code reads, as Setup and Remove run it, and
// refuses to write it outside the folder in place of its %[2]s, the temporary folder of its test.
const fakeClaude = `#!/bin/sh
config="${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json"
case "$1 $config" in
"mcp %[2]s/"*) ;;
"mcp "*) echo "a fake claude writes in its test alone, not in $config" >&2; exit 1 ;;
esac
case "$1 $2" in
"--version ") echo "%[1]s (Claude Code)" ;;
"mcp add-json") printf '{"mcpServers": {"remember": %%s}}\n' "$6" >"$config" ;;
"mcp remove") echo '{}' >"$config" ;;
*) echo "unknown command: $*" >&2; exit 1 ;;
esac
`

// claudeCode returns Claude Code, which runs a fake claude of version instead of the one of the
// machine.
func claudeCode(t *testing.T, version string) agent.New {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "claude")
	script := fmt.Appendf(nil, fakeClaude, version, filepath.Dir(dir))
	require.NoError(t, os.WriteFile(path, script, 0o700)) //nolint:gosec // an executable
	return func(folders agent.Folders) agent.Agent {
		return claudecode.NewWith(folders, claudecode.Options{Binary: path})
	}
}

// failAfter takes n writes, then refuses every other.
type failAfter struct{ n int }

func (f *failAfter) Write(p []byte) (int, error) {
	if f.n == 0 {
		return 0, errors.New("closed")
	}
	f.n--
	return len(p), nil
}
