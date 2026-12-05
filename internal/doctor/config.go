package doctor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/config"
)

// configCheck tells whether the server can read its configuration, as it starts: the network its
// definition sets, when the session starts it, wins over the file.
type configCheck struct {
	home      config.Home
	autostart autostart.Autostart
	server    config.Server
	err       error
}

// NewConfigCheck returns the check of the configuration of the server of home, which autostart
// may start with the session: server as it was loaded, or err, why it could not be.
func NewConfigCheck(home config.Home, a autostart.Autostart, server config.Server, err error) Check {
	return configCheck{home: home, autostart: a, server: server, err: err}
}

func (configCheck) Name() string { return "config" }

func (c configCheck) Run(ctx context.Context) Result {
	file := c.home.ConfigFile()
	if c.err != nil {
		return Fail(c.err.Error(), "correct "+file+" where it says, or move it away for the defaults")
	}
	server := c.server
	fromInstall := false
	if state, err := c.autostart.State(ctx); err == nil && state.Installed {
		job := state.Server
		fromInstall = job.Network != "" || job.Address != "" || job.PublicURL != ""
		server.Network = config.Network{
			Mode:      cmp.Or(config.NetworkMode(job.Network), server.Network.Mode),
			Address:   cmp.Or(job.Address, server.Network.Address),
			PublicURL: cmp.Or(job.PublicURL, server.Network.PublicURL),
		}
	}
	if fromInstall {
		if err := server.Validate(); err != nil {
			return Fail(fmt.Sprintf("the network the server starts with is refused: %v", err),
				"run `remember install` again with a network the server can serve: --network and --public-url")
		}
	}
	network := fmt.Sprintf("network %s", server.Network.Mode)
	if server.Network.Mode != config.NetworkOff {
		network += " at " + server.Network.PublicURL
	}
	if fromInstall {
		network += " (from remember install)"
	}
	models := fmt.Sprintf("models %s and %s", roleOf("fast", server.Models.Fast), roleOf("strong", server.Models.Strong))
	if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
		return OK("no " + file + ", the defaults: " + network + ", " + models)
	}
	return OK(file + ": " + network + ", " + models)
}

// roleOf says what runs a role: fast haiku through claude.
func roleOf(name string, role config.Role) string {
	return name + " " + role.Model + " through " + role.Provider
}
