package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/hubloo/remember/internal/agent"
)

const (
	// serverName is the name of the MCP server of Remember among those of the user.
	serverName = "remember"
	// memoryEnv is the variable of the environment that turns off the memory Claude Code keeps on
	// its own, which Remember replaces, set to memoryEnvOff.
	memoryEnv    = "CLAUDE_CODE_DISABLE_AUTO_MEMORY"
	memoryEnvOff = "1"
)

var (
	// memoryKey turns that memory off in a session where memoryVariable says nothing
	// (variableSays).
	memoryKey = []string{"autoMemoryEnabled"}
	// memoryVariable turns that memory off whatever the environment a session starts with, where a
	// program that starts sessions may set it to 0: Claude Code reads the variable before
	// memoryKey, and lays the env of the user settings over that environment. The env of the
	// settings of a project, of managed settings or of --settings lays over it in turn.
	memoryVariable = []string{"env", memoryEnv}
	// serverKey is where the MCP server of Remember sits among the servers of the user.
	serverKey = []string{"mcpServers", serverName}
	// memoryOff is the value of memoryKey that turns the memory off.
	memoryOff = json.RawMessage("false")
	// variableOff is the value of memoryVariable Setup writes to turn the memory off.
	variableOff = json.RawMessage(`"` + memoryEnvOff + `"`)
)

// settingsPath is the file of the settings of the user: in the folder of the settings of Claude
// Code, ~/.claude unless the user moved it.
func (c *claudeCode) settingsPath() string {
	if c.folders.Config != "" {
		return filepath.Join(c.folders.Config, "settings.json")
	}
	return filepath.Join(c.folders.Home, ".claude", "settings.json")
}

// configPath is the file of the configuration Claude Code keeps for the user, its MCP servers
// among others: next to the folder of its settings, ~/.claude.json, unless the user moved them, in
// it then. Remember only reads it: Claude Code writes it all the time, under a lock of its own,
// and claude registers the server.
func (c *claudeCode) configPath() string {
	if c.folders.Config != "" {
		return filepath.Join(c.folders.Config, ".claude.json")
	}
	return filepath.Join(c.folders.Home, ".claude.json")
}

// files are the files of Claude Code Setup reads: the settings, which it writes, and the
// configuration, whose MCP server of Remember it reads.
type files struct {
	settings, config *jsonFile
	// server is the MCP server of the name of Remember in the configuration; nil when there is none.
	server json.RawMessage
}

func (c *claudeCode) readFiles() (*files, error) {
	settings, err := readJSONFile(c.settingsPath())
	if err != nil {
		return nil, err
	}
	config, err := readJSONFile(c.configPath())
	if err != nil {
		return nil, err
	}
	server, _, err := config.lookup(serverKey)
	if err != nil {
		return nil, err
	}
	return &files{settings: settings, config: config, server: server}, nil
}

func (c *claudeCode) Setup(ctx context.Context, options agent.SetupOptions) (agent.Change, error) {
	if !filepath.IsAbs(options.Program) {
		return agent.Change{}, fmt.Errorf("%w: %q", agent.ErrInvalidProgram, options.Program)
	}
	cli, err := c.find()
	if err != nil {
		return agent.Change{}, err
	}
	if err := cli.check(ctx); err != nil {
		return agent.Change{}, err
	}
	rec, _, err := c.readRecord()
	if err != nil {
		return agent.Change{}, err
	}
	f, err := c.readFiles()
	if err != nil {
		return agent.Change{}, err
	}
	before, err := marshal(rec)
	if err != nil {
		return agent.Change{}, err
	}
	if err := installHooks(f.settings, rec, options.Program); err != nil {
		return agent.Change{}, err
	}
	if err := rec.set(f.settings, memoryKey, memoryOff); err != nil {
		return agent.Change{}, err
	}
	variable, _, err := f.settings.lookup(memoryVariable)
	if err != nil {
		return agent.Change{}, err
	}
	// A value that already turns the memory off is left as it is, with nothing to put back.
	if variableSays(variable) != saysOff {
		if err := rec.set(f.settings, memoryVariable, variableOff); err != nil {
			return agent.Change{}, err
		}
	}
	if f.settings.dirty && !f.settings.exists {
		rec.created(place{})
	}
	register := !runs(f.server, options.Program)
	if register {
		if !rec.Registered && f.server != nil && !rec.isServer(f.server) {
			rec.Replaced = f.server
		}
		rec.Registered = true
	}
	rec.Program, rec.Folder = options.Program, c.folders.Config
	after, err := marshal(rec)
	if err != nil {
		return agent.Change{}, err
	}
	// The record is written first: files changed without it would keep changes Remove could not
	// put back.
	if string(after) != string(before) {
		if err := c.writeRecord(after); err != nil {
			return agent.Change{}, err
		}
	}
	var written []string
	if f.settings.dirty {
		if err := f.settings.write(); err != nil {
			return agent.Change{}, err
		}
		written = append(written, f.settings.name)
	}
	if register {
		if f.server != nil {
			if err := cli.unregister(ctx); err != nil {
				return agent.Change{Files: written}, err
			}
		}
		if err := cli.register(ctx, server(options.Program)); err != nil {
			return agent.Change{Files: written}, err
		}
		written = append(written, f.config.name)
	}
	return agent.Change{Files: written}, nil
}

func (c *claudeCode) Remove(ctx context.Context) (agent.Change, error) {
	rec, found, err := c.readRecord()
	if err != nil {
		return agent.Change{}, err
	}
	f, err := c.readFiles()
	if err != nil {
		return agent.Change{}, err
	}
	// The server is Remember's when it runs the program Setup registered; without the record of
	// Setup, when it runs any program of Remember.
	unregister := found && rec.Registered && runs(f.server, rec.Program) || !found && rec.isServer(f.server)
	var cli *claude
	if unregister {
		if cli, err = c.find(); err != nil {
			return agent.Change{}, err
		}
	}
	touched, err := removeHooks(f.settings, rec.ours)
	if err != nil {
		return agent.Change{}, err
	}
	if !found {
		// Without the record of Setup, what Remember made is what held its own and holds nothing
		// more once they are gone: its hooks and their lists. The memory is left as it is, since
		// nothing says what it was, and named when Remember was there.
		rec.Created = touched
	}
	var left []string
	if !found && (f.settings.dirty || unregister) {
		if left, err = memoryLeft(f.settings); err != nil {
			return agent.Change{}, err
		}
	}
	for _, s := range rec.Keys {
		if err := s.restore(f.settings); err != nil {
			return agent.Change{}, err
		}
	}
	if err := rec.prune(f.settings); err != nil {
		return agent.Change{}, err
	}
	var written []string
	if f.settings.dirty {
		if err := f.settings.write(); err != nil {
			return agent.Change{}, err
		}
		written = append(written, f.settings.name)
	}
	if unregister {
		if err := cli.unregister(ctx); err != nil {
			return agent.Change{Files: written}, err
		}
		if rec.Replaced != nil {
			if err := cli.register(ctx, rec.Replaced); err != nil {
				return agent.Change{Files: written}, err
			}
		}
		written = append(written, f.config.name)
	}
	return agent.Change{Files: written, Left: left}, c.deleteRecord()
}

// server is the MCP server of Remember: the program, which serves the tools of the session on its
// standard input and output.
func server(program string) json.RawMessage {
	data, _ := marshal(struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	}{Type: "stdio", Command: program, Args: []string{"mcp"}, Env: map[string]string{}})
	return data
}

// serverEntry is what Remember reads of an MCP server of the user.
type serverEntry struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// runOf returns the program an MCP server runs `<program> mcp` of; empty for any other server.
func runOf(raw json.RawMessage) string {
	var entry serverEntry
	if raw == nil || json.Unmarshal(raw, &entry) != nil || !slices.Equal(entry.Args, []string{"mcp"}) {
		return ""
	}
	return entry.Command
}

// runs says whether an MCP server runs the server of a program.
func runs(raw json.RawMessage, program string) bool {
	run := runOf(raw)
	return run != "" && run == program
}

// isServer says whether an MCP server runs the server of Remember.
func (r *record) isServer(raw json.RawMessage) bool {
	return r.isProgram(runOf(raw))
}
