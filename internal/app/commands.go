package app

import (
	"errors"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/fx"
	"golang.org/x/term"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/launchagent"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// Commands are the commands of the server: serve, install, uninstall, provider, and those of its
// administration, over its socket: pair, users and restore.
func Commands() []*cobra.Command {
	return commands(system{
		autostart:    openAutostart,
		program:      os.Executable,
		check:        Check,
		startTimeout: installStartTimeout,
		poll:         installPoll,
		admin:        admin,
		statusPoll:   statusPoll,
		terminal:     terminal,
		readHidden:   term.ReadPassword,
	})
}

func commands(sys system) []*cobra.Command {
	return []*cobra.Command{
		serveCommand(sys.serve),
		installCommand(sys),
		uninstallCommand(sys),
		providerCommand(sys),
		pairCommand(sys),
		usersCommand(sys),
		restoreCommand(sys),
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
	// admin is the administration of the server of a home folder, over its socket; statusPoll is
	// how often the install asks it how it stands while its embedder gets ready.
	admin      func(config.Home) (client.Admin, error)
	statusPoll time.Duration
	// terminal returns the descriptor of r when r is a terminal.
	terminal func(r io.Reader) (int, bool)
	// readHidden reads a line from the terminal fd without showing it.
	readHidden func(fd int) ([]byte, error)
}

// admin is the administration of the server of home, over its socket, which a home whose socket
// does not fit refuses.
func admin(home config.Home) (client.Admin, error) {
	return client.NewAdmin(home)
}

// openAdmin returns the administration of the server of the home folder of the environment, over
// its socket: a home the environment names wrong, or whose socket does not fit, is refused.
func openAdmin(sys system) (client.Admin, error) {
	home, err := config.LoadHome()
	if err != nil {
		return nil, refused(err)
	}
	a, err := sys.admin(home)
	if err != nil {
		return nil, refused(err)
	}
	return a, nil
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

// terminal returns the descriptor of r when r is a terminal.
func terminal(r io.Reader) (int, bool) {
	f, ok := r.(*os.File)
	if !ok {
		return 0, false
	}
	fd := int(f.Fd()) //nolint:gosec // a descriptor fits an int
	return fd, term.IsTerminal(fd)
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
