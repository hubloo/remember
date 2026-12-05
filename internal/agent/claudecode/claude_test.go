package claudecode_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

// executable is the binary of the tests, which is the claude of the tests too when it runs through
// a link named claude.
var executable string

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "claude" {
		c := claude{path: os.Args[0], dir: filepath.Dir(os.Args[0])}
		os.Exit(c.run(os.Environ(), os.Args[1:], os.Stdout, os.Stderr))
	}
	var err error
	if executable, err = os.Executable(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// claude is a fake claude of a test, in a folder of its own: it prints the version of its version
// file, registers and removes the MCP servers of the user in the configuration Claude Code reads,
// fails a command its fails file starts, and logs the commands it runs in its calls file. It is a
// link to the binary of the tests, which most tests run in their own process instead: the binary
// of the tests takes a second to start with the race detector.
type claude struct {
	path, dir string
}

// newClaude returns a fake claude of a version.
func newClaude(t *testing.T, version string) claude {
	t.Helper()
	dir := t.TempDir()
	c := claude{path: filepath.Join(dir, "claude"), dir: dir}
	require.NoError(t, os.Symlink(executable, c.path))
	write(t, filepath.Join(dir, "version"), version)
	return c
}

// agent returns Claude Code in folders, which runs this claude in the process of the test.
func (c claude) agent(folders agent.Folders) agent.Agent {
	return claudecode.NewStarting(folders, c.path, c.agentRun)
}

// agentRun runs the command of claude cmd says in the process of the test.
func (c claude) agentRun(cmd *exec.Cmd) error {
	if code := c.run(cmd.Env, cmd.Args[1:], cmd.Stdout, cmd.Stderr); code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}

// calls returns the commands claude ran, one by line.
func (c claude) calls(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.dir, "calls"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// fail makes the commands that start with command fail.
func (c claude) fail(t *testing.T, command string) {
	t.Helper()
	write(t, filepath.Join(c.dir, "fails"), command)
}

// run runs a command of claude in an environment, and returns its exit code.
func (c claude) run(environ, args []string, stdout, stderr io.Writer) int {
	command := strings.Join(args, " ")
	if err := appendLine(filepath.Join(c.dir, "calls"), command); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if fails, _ := os.ReadFile(filepath.Join(c.dir, "fails")); len(fails) > 0 && strings.HasPrefix(command, string(fails)) {
		fmt.Fprintln(stderr, "Error: the configuration is locked")
		return 1
	}
	var edit func(servers map[string]json.RawMessage) error
	switch {
	case command == "--version":
		version, err := os.ReadFile(filepath.Join(c.dir, "version"))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s (Claude Code)\n", version)
		return 0
	case len(args) == 6 && strings.HasPrefix(command, "mcp add-json --scope user "):
		edit = func(servers map[string]json.RawMessage) error {
			if _, ok := servers[args[4]]; ok {
				return fmt.Errorf("MCP server %s already exists in user config", args[4])
			}
			if !json.Valid([]byte(args[5])) {
				return errors.New("invalid JSON")
			}
			servers[args[4]] = json.RawMessage(args[5])
			return nil
		}
	case len(args) == 5 && strings.HasPrefix(command, "mcp remove --scope user "):
		edit = func(servers map[string]json.RawMessage) error {
			if _, ok := servers[args[4]]; !ok {
				return fmt.Errorf("no user-scoped MCP server found with name: %s", args[4])
			}
			delete(servers, args[4])
			return nil
		}
	default:
		fmt.Fprintln(stderr, "unknown command")
		return 2
	}
	if err := editServers(environ, edit); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	return 0
}

// editServers edits the MCP servers of the configuration of the user, where Claude Code keeps it:
// in CLAUDE_CONFIG_DIR, or in the home folder. A home outside the folder of the temporary files is
// refused: a fake claude never writes the configuration of whoever runs the tests.
func editServers(environ []string, edit func(servers map[string]json.RawMessage) error) error {
	var home, folder string
	for _, kv := range environ {
		if value, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = value
		}
		if value, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok {
			folder = value
		}
	}
	if !strings.HasPrefix(home, filepath.Clean(os.TempDir())) {
		return fmt.Errorf("the home folder %s is not one of a test", home)
	}
	path := filepath.Join(home, ".claude.json")
	if folder != "" {
		path = filepath.Join(folder, ".claude.json")
	}
	config := map[string]json.RawMessage{}
	servers := map[string]json.RawMessage{}
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		data, err = nil, nil
	}
	if err == nil && len(bytes.TrimSpace(data)) > 0 {
		err = json.Unmarshal(data, &config)
	}
	if raw, ok := config["mcpServers"]; ok && err == nil {
		err = json.Unmarshal(raw, &servers)
	}
	if err == nil {
		err = edit(servers)
	}
	if err == nil {
		config["mcpServers"], err = json.Marshal(servers)
	}
	if err == nil {
		data, err = json.MarshalIndent(config, "", "  ")
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	return err
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(filepath.Clean(path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, line); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
