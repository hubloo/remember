package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/hubloo/remember/internal/agent"
)

func (c *claudeCode) Plug(ctx context.Context, options agent.PlugOptions) (agent.Plug, error) {
	if !filepath.IsAbs(options.Program) {
		return agent.Plug{}, fmt.Errorf("%w: %q", agent.ErrInvalidProgram, options.Program)
	}
	status, err := c.Status(ctx)
	if err != nil {
		return agent.Plug{}, err
	}
	hooks, err := installedHooks(options.Program)
	if err != nil {
		return agent.Plug{}, err
	}
	servers, err := marshal(object{{key: serverName, value: server(options.Program)}})
	if err != nil {
		return agent.Plug{}, err
	}
	return agent.Plug{
		Present: status.Runs(),
		Hooks:   hooks,
		Servers: servers,
		Env:     map[string]string{memoryEnv: memoryEnvOff},
		Minimum: minimum.String(),
	}, nil
}

// installedHooks returns the hooks of the settings once Setup installed the hooks of program in
// settings that held none: the plug of a host is what Setup writes, by the same code, so that the
// two never differ.
func installedHooks(program string) (json.RawMessage, error) {
	settings := &jsonFile{root: object{}}
	if err := installHooks(settings, &record{Program: program}, program); err != nil {
		return nil, err
	}
	hooks, _ := settings.root.get(hooksKey)
	return hooks, nil
}
