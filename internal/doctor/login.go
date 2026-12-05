package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/config"
)

// loginCheck tells whether the program of a provider can authenticate for the account of the
// server, which runs it for its models: logged in, or given a key for each provider of its type.
type loginCheck struct {
	home      config.Home
	autostart autostart.Autostart
	provider  Provider
	// names are the names of the providers of the configuration of that type the models use.
	names []string
}

// NewLoginCheck returns the check that the program of provider can authenticate for the server of
// home, which autostart starts with the session; names are the providers of the configuration of
// its type that the models use, any of which may have a key of its own.
func NewLoginCheck(home config.Home, a autostart.Autostart, provider Provider, names []string) Check {
	return loginCheck{home: home, autostart: a, provider: provider, names: names}
}

func (loginCheck) Name() string { return "login" }

func (c loginCheck) Run(ctx context.Context) Result {
	keyless := c.keyless()
	if len(c.names) > 0 && len(keyless) == 0 {
		return OK(fmt.Sprintf("%s runs with the key kept for %s", c.provider.Title(), strings.Join(c.names, ", ")))
	}
	logIn := fmt.Sprintf("run `%s` once and log in", c.provider.Command())
	if len(keyless) > 0 {
		logIn += fmt.Sprintf(", or keep a key for %s: `remember provider key %s`", keyless[0], keyless[0])
	}
	start := c.start(ctx)
	program, err := c.provider.Find(ctx, start.Path)
	if errors.Is(err, ErrNotInstalled) {
		program, err = c.provider.FindInstalled(ctx)
	}
	switch {
	case errors.Is(err, ErrNotInstalled):
		return Fail(fmt.Sprintf("%s is not installed where the server looks for %s", c.provider.Title(), c.provider.Command()),
			fmt.Sprintf("install %s, then "+fixInstall, c.provider.Title(), "`"+c.provider.Command()+"`"))
	case err != nil:
		return Fail(fmt.Sprintf("%s cannot be read: %v", c.provider.Title(), err), logIn)
	}
	login, err := c.provider.Login(ctx, program, start)
	switch {
	case err != nil:
		return Fail(fmt.Sprintf("whether %s is logged in cannot be read: %v", c.provider.Title(), err), logIn)
	case !login.LoggedIn:
		return Fail(c.provider.Title()+" is not logged in for this account, and the server runs its models with it", logIn)
	case login.Method != "":
		return OK(fmt.Sprintf("%s is logged in (%s)", c.provider.Title(), login.Method))
	}
	return OK(c.provider.Title() + " is logged in")
}

// keyless returns the names of the providers no key is kept for, which run on the login of the
// account. A key is kept in a file of its own under the secrets of the server
// (docs/conventions/config.md), which the check sees without opening it.
func (c loginCheck) keyless() []string {
	var keyless []string
	for _, name := range c.names {
		info, err := os.Stat(filepath.Join(c.home.Secrets(), name))
		if err != nil || !info.Mode().IsRegular() {
			keyless = append(keyless, name)
		}
	}
	return keyless
}

// start is how the server starts: with the session of its account when it is installed to, or
// else from a shell such as the doctor's, where `remember serve` would run.
func (c loginCheck) start(ctx context.Context) Start {
	state, err := c.autostart.State(ctx)
	if err != nil || !state.Installed {
		return Start{}
	}
	return Start{Path: state.Path, WithSession: true}
}
