package claudecode

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/hubloo/remember/internal/agent"
)

func (c *claudeCode) settingsPath() string {
	return filepath.Join(c.folders.Home, ".claude", "settings.json")
}

func (c *claudeCode) Setup(_ context.Context, options agent.SetupOptions) (agent.Change, error) {
	if !filepath.IsAbs(options.Program) {
		return agent.Change{}, fmt.Errorf("%w: %q", agent.ErrInvalidProgram, options.Program)
	}
	settings, err := readJSONFile(c.settingsPath())
	if err != nil {
		return agent.Change{}, err
	}
	if err := installHooks(settings, options.Program); err != nil {
		return agent.Change{}, err
	}
	return write(settings)
}

func (c *claudeCode) Remove(_ context.Context) (agent.Change, error) {
	settings, err := readJSONFile(c.settingsPath())
	if err != nil {
		return agent.Change{}, err
	}
	if err := removeHooks(settings, oursFor("")); err != nil {
		return agent.Change{}, err
	}
	return write(settings)
}

// write writes the settings when Remember changed them.
func write(settings *jsonFile) (agent.Change, error) {
	if !settings.dirty {
		return agent.Change{}, nil
	}
	if err := settings.write(); err != nil {
		return agent.Change{}, err
	}
	return agent.Change{Files: []string{settings.name}}, nil
}
