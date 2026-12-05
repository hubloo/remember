package config

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hubloo/remember/pkg/kit/config"
)

// ErrInvalidAgentFolder is returned for a folder of the settings of an agent that is not an
// absolute path.
var ErrInvalidAgentFolder = errors.New("INVALID_AGENT_FOLDER")

// Agents is where the agents Remember plugs into keep their settings, when the user moved them
// from their default. Only the commands that change those settings read it: setup, its removal and
// the doctor.
type Agents struct {
	// ClaudeCode is the folder of the settings of Claude Code, from CLAUDE_CONFIG_DIR: an absolute
	// path, or empty for its default, ~/.claude.
	ClaudeCode string
}

// Folder is the folder of the settings of the agent the command line knows by name
// (`remember setup <name>`) when the user moved them; empty for their default, and for an agent
// whose settings do not move.
func (a Agents) Folder(name string) string {
	folders := map[string]string{"claude-code": a.ClaudeCode}
	return folders[name]
}

// agentsEnvironment is what the agents read from the environment. CLAUDE_CONFIG_DIR is the one
// variable Remember reads that does not start with REMEMBER_: it is how the user tells Claude Code
// where its settings are, which Remember changes for it.
type agentsEnvironment struct {
	ClaudeCode string `env:"CLAUDE_CONFIG_DIR"`
}

// LoadAgents reads where the agents keep their settings from the environment, and refuses a
// folder that is not an absolute path: a hook runs in the folder of each session, where a relative
// one would name another folder each time.
func LoadAgents() (Agents, error) {
	env, err := config.Load[agentsEnvironment]()
	if err != nil {
		return Agents{}, err
	}
	if env.ClaudeCode == "" {
		return Agents{}, nil
	}
	if !filepath.IsAbs(env.ClaudeCode) {
		return Agents{}, fmt.Errorf("%w: the folder of the settings of Claude Code %q is not an absolute path (CLAUDE_CONFIG_DIR)",
			ErrInvalidAgentFolder, env.ClaudeCode)
	}
	return Agents{ClaudeCode: filepath.Clean(env.ClaudeCode)}, nil
}
