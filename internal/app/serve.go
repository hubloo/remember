package app

import (
	"errors"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/pkg/kit/cli"
	"github.com/hubloo/remember/pkg/kit/logger"
	"github.com/hubloo/remember/pkg/version"
)

// The messages of the log of the server that remember install reads.
const (
	// startingMessage is the first line of a process of the server: what follows in the log is
	// its own.
	startingMessage = "starting"
	// listeningMessage is the line of each listener the server opens, with its name and its
	// address (transport.Serve).
	listeningMessage = "listening"
	// runningMessage is the line of a server that found another one running on its home folder,
	// and exits.
	runningMessage = "another server runs on this home folder"
)

// serveCommand is `remember serve`: the server, until it is stopped. It logs on its standard error,
// which the session appends to the log of the server when it starts it (autostart.Server.Log). A
// second server on the same home folder exits at once with 0, so that the session does not start
// it again and again.
func serveCommand(opts []fx.Option) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the server of the memory until it is stopped",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.LoadServer()
			if err != nil {
				return &cli.ExitError{Code: cli.ExitRefused, Err: err}
			}
			log, err := logger.New(cmd.ErrOrStderr(), cfg.Log.Level, cfg.Log.Pretty)
			if err != nil {
				return &cli.ExitError{Code: cli.ExitRefused, Err: err}
			}
			log.Info().Str("version", cli.Describe(version.Current())).Str("home", cfg.Home.Dir).Msg(startingMessage)
			err = Run(cmd.Context(), cfg, log, opts...)
			switch {
			case errors.Is(err, transport.ErrServerRunning):
				log.Warn().Str("home", cfg.Home.Dir).Msg(runningMessage)
				return nil
			case errors.Is(err, ErrCannotRun):
				return &cli.ExitError{Code: cli.ExitRefused, Err: err}
			case err != nil:
				return err
			}
			log.Info().Msg("stopped")
			return nil
		},
	}
}
