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
	// inSettings and inConfig name the two files Setup changes in the record: the settings of the
	// user, which hold the hooks and the memory, and the configuration of Claude Code, which holds
	// the MCP servers of the user.
	inSettings = "settings"
	inConfig   = "config"
)

var (
	// memoryKey turns off the memory Claude Code keeps on its own, which Remember replaces.
	memoryKey = []string{"autoMemoryEnabled"}
	// serverKey is where the MCP server of Remember sits among the servers of the user.
	serverKey = []string{"mcpServers", serverName}
	// memoryOff is the value of memoryKey that turns the memory off.
	memoryOff = json.RawMessage("false")
)

// files are the files of Claude Code that Setup changes.
type files struct {
	settings, config *jsonFile
}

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
// it then.
func (c *claudeCode) configPath() string {
	if c.folders.Config != "" {
		return filepath.Join(c.folders.Config, ".claude.json")
	}
	return filepath.Join(c.folders.Home, ".claude.json")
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
	return &files{settings: settings, config: config}, nil
}

// of returns the file a record names.
func (f *files) of(name string) *jsonFile {
	if name == inConfig {
		return f.config
	}
	return f.settings
}

// write writes the files Remember changed, and returns the names of those it wrote.
func (f *files) write() ([]string, error) {
	var written []string
	for _, file := range []*jsonFile{f.settings, f.config} {
		if !file.dirty {
			continue
		}
		if err := file.write(); err != nil {
			return written, err
		}
		written = append(written, file.name)
	}
	return written, nil
}

func (c *claudeCode) Setup(_ context.Context, options agent.SetupOptions) (agent.Change, error) {
	if !filepath.IsAbs(options.Program) {
		return agent.Change{}, fmt.Errorf("%w: %q", agent.ErrInvalidProgram, options.Program)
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
	if err := rec.set(f, inSettings, memoryKey, memoryOff, nil); err != nil {
		return agent.Change{}, err
	}
	if err := rec.set(f, inConfig, serverKey, server(options.Program), rec.isServer); err != nil {
		return agent.Change{}, err
	}
	for _, file := range []string{inSettings, inConfig} {
		if target := f.of(file); target.dirty && !target.exists {
			rec.created(place{File: file})
		}
	}
	rec.Program, rec.Folder = options.Program, c.folders.Config
	after, err := marshal(rec)
	if err != nil {
		return agent.Change{}, err
	}
	// The record is written first: files written without it would keep changes Remove could not
	// put back.
	if string(after) != string(before) {
		if err := c.writeRecord(after); err != nil {
			return agent.Change{}, err
		}
	}
	written, err := f.write()
	return agent.Change{Files: written}, err
}

func (c *claudeCode) Remove(_ context.Context) (agent.Change, error) {
	rec, found, err := c.readRecord()
	if err != nil {
		return agent.Change{}, err
	}
	f, err := c.readFiles()
	if err != nil {
		return agent.Change{}, err
	}
	touched, err := removeHooks(f.settings, rec.ours)
	if err != nil {
		return agent.Change{}, err
	}
	if !found {
		// Without the record of Setup, what Remember made is what held its own and holds nothing
		// more once they are gone: its server, its hooks and their lists. The memory is left as it
		// is, since nothing says what it was.
		rec.Created = touched
		if err := rec.forgetServer(f); err != nil {
			return agent.Change{}, err
		}
	}
	for _, s := range rec.Keys {
		if err := s.restore(f.of(s.File)); err != nil {
			return agent.Change{}, err
		}
	}
	if err := rec.prune(f); err != nil {
		return agent.Change{}, err
	}
	written, err := f.write()
	if err != nil {
		return agent.Change{Files: written}, err
	}
	return agent.Change{Files: written}, c.deleteRecord()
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

// isServer says whether an entry of the MCP servers runs the server of Remember.
func (r *record) isServer(raw json.RawMessage) bool {
	var entry struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if json.Unmarshal(raw, &entry) != nil {
		return false
	}
	return slices.Equal(entry.Args, []string{"mcp"}) && r.isProgram(entry.Command)
}

// forgetServer removes the MCP server of Remember when it is there.
func (r *record) forgetServer(f *files) error {
	value, ok, err := f.config.lookup(serverKey)
	if err != nil || !ok || !r.isServer(value) {
		return err
	}
	if _, err := f.config.store(serverKey, nil); err != nil {
		return err
	}
	r.Created = append(r.Created, place{File: inConfig, Path: serverKey[:1]})
	return nil
}
