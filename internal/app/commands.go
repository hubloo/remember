package app

import (
	"errors"
	"os"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/launchagent"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// Commands are the commands of the server: serve, install and uninstall.
func Commands() []*cobra.Command {
	return commands(system{
		autostart:    openAutostart,
		program:      os.Executable,
		check:        Check,
		startTimeout: installStartTimeout,
		poll:         installPoll,
	})
}

func commands(sys system) []*cobra.Command {
	return []*cobra.Command{
		serveCommand(sys.serve),
		installCommand(sys),
		uninstallCommand(sys),
	}
}

// system is what the commands reach outside their process, which their tests replace.
type system struct {
	// serve is added to the modules of the server, for a test to replace a module.
	serve []fx.Option
	// autostart opens the Autostart of the system the program runs on.
	autostart func() (autostart.Autostart, error)
	// program is the path of the program that runs, which the install starts with the session.
	program func() (string, error)
	// check refuses a configuration the server would not start with.
	check func(config.Server) error
	// startTimeout bounds the wait of the install for the server to say it listens; poll is how
	// often it reads the log meanwhile.
	startTimeout, poll time.Duration
}

// openAutostart opens the Autostart of the system the program runs on.
func openAutostart() (autostart.Autostart, error) {
	var a autostart.Autostart
	err := fx.New(
		fx.NopLogger, autostart.Module, launchagent.Module, fx.Populate(&a),
	).Err()
	if err != nil {
		return nil, err //nolint:wrapcheck // already says what failed
	}
	return a, nil
}

// exit ends a command with err and the exit code of its kind: refused for a configuration or a
// value the command does not take, a problem of the machine for a system the command cannot work
// on, failed otherwise.
func exit(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, autostart.ErrUnsupported):
		return &cli.ExitError{Code: cli.ExitMachine, Err: err}
	case errors.Is(err, autostart.ErrInvalid):
		return &cli.ExitError{Code: cli.ExitRefused, Err: err}
	}
	return err
}

// refused ends a command with err, which refuses what it was given.
func refused(err error) error {
	return &cli.ExitError{Code: cli.ExitRefused, Err: err}
}
