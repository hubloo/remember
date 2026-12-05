package doctor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/config"
)

// fixInstall is how to install the server again, from a shell whose PATH the server then takes.
const fixInstall = "run `remember install` again from a shell where %s runs: the server takes its PATH"

// autostartCheck tells whether the server starts with the session of its account, as the home
// folder of the doctor, and whether its PATH finds the programs of the providers it runs.
type autostartCheck struct {
	home      config.Home
	autostart autostart.Autostart
	providers []Provider
}

// NewAutostartCheck returns the check that autostart starts the server of home with the session,
// and that its PATH finds the program of each of providers, those the server runs its models with.
func NewAutostartCheck(home config.Home, a autostart.Autostart, providers []Provider) Check {
	return autostartCheck{home: home, autostart: a, providers: providers}
}

func (autostartCheck) Name() string { return "autostart" }

func (c autostartCheck) Run(ctx context.Context) Result {
	state, err := c.autostart.State(ctx)
	switch {
	case errors.Is(err, autostart.ErrUnsupported):
		return Warn("the server cannot start with the session on this system",
			"run `remember serve` yourself, under the service manager of the system")
	case err != nil:
		return Fail(fmt.Sprintf("how the server starts cannot be read: %v", err), "run `remember install` again")
	case !state.Installed:
		return Warn("the server does not start with your session: it stops when its shell does",
			"run `remember install`")
	case filepath.Clean(state.Server.Home) != c.home.Dir:
		return Fail(fmt.Sprintf("the server that starts with your session keeps its memory in %s, not %s",
			state.Server.Home, c.home.Dir),
			"run `remember install` with the REMEMBER_HOME of the server you want")
	}
	if err := state.Server.Check(); err != nil {
		return Fail(err.Error(), "run `go install github.com/hubloo/remember@latest`, then `remember install` again")
	}
	path := state.Path
	found := make([]string, 0, len(c.providers))
	var missed []string
	var fixMissed string
	for _, provider := range c.providers {
		fix := fmt.Sprintf(fixInstall, "`"+provider.Command()+"`")
		program, err := provider.Find(ctx, path)
		if errors.Is(err, ErrNotInstalled) {
			// The server runs the one its installer put in its place, as long as it is there.
			program, err = provider.FindInstalled(ctx)
			if err == nil {
				missed = append(missed, provider.Command()+", and runs the one at "+program.Path)
				fixMissed = cmp.Or(fixMissed, fix)
				continue
			}
		}
		switch {
		case errors.Is(err, ErrNotInstalled):
			return Fail(fmt.Sprintf("the server does not find %s, which it runs for its models, in its PATH nor where its installers put it",
				provider.Command()), fmt.Sprintf("install %s, then %s", provider.Title(), fix))
		case err != nil:
			return Fail(fmt.Sprintf("%s cannot be read where the server runs it: %v", provider.Command(), err), fix)
		}
		found = append(found, provider.Command()+" at "+program.Path)
	}
	finding := "the server starts with your session"
	if where := c.autostart.Where(); where != "" {
		finding += " (" + where + ")"
	}
	if !state.Loaded {
		return Warn(finding+", but the session does not hold it now: it starts again at your next login",
			"run `remember install` again to start it now")
	}
	if len(missed) > 0 {
		return Warn(finding+", but its PATH misses "+strings.Join(missed, "; "), fixMissed)
	}
	if len(found) > 0 {
		finding += "; its PATH finds " + strings.Join(found, ", ")
	}
	return OK(finding)
}
