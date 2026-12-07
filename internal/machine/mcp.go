package machine

import (
	"fmt"
	"io"
	"os"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/pkg/kit/logger"
)

func mcpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Serve the tools of the memory to a session of an agent, over its standard input and output",
		Long: "Serve the tools of the memory, search, get and remember, to a session of an agent, over its " +
			"standard input and output: the agent starts it for each session, as `remember setup` installed it, " +
			"in the folder of the session, whose project the tools read and write. It logs to client/hooks.log " +
			"in the home folder of Remember, since its output is the protocol. With REMEMBER_INTERNAL=1 in its " +
			"environment, it exits at once and serves nothing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// A session where Remember is switched off gets no tool, and its home is never read.
			if config.Internal() {
				return nil
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			log, closeLog := openLog(cfg, cmd.ErrOrStderr())
			defer closeLog()
			log = log.With().Str("command", "mcp").Logger()
			memory, _, err := openMemory(cfg.Home)
			if err != nil {
				log.Error().Err(err).Msg("the memory cannot be reached")
				return err
			}
			// A session whose project cannot be read still reads and writes what holds for its
			// person.
			p, err := currentProject(cmd.Context())
			if err != nil {
				log.Warn().Err(err).Msg("the session works in no project")
			}
			return mcp.NewServer(memory, p, log).Run(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}

// openLog opens the log of the hooks, which the commands an agent runs share, and returns it with
// what closes it. A log that cannot be opened is no reason to fail the agent: the command logs to
// fallback instead, the standard error the agent keeps.
func openLog(cfg config.Client, fallback io.Writer) (zerolog.Logger, func()) {
	f, err := appendLog(cfg.Home)
	if err != nil {
		log := newLogger(fallback, cfg.Log)
		log.Warn().Err(err).Msg("the log of the hooks cannot be opened")
		return log, func() {}
	}
	return newLogger(f, cfg.Log), func() { _ = f.Close() }
}

// appendLog opens the log of the hooks to append to it, made for its owner alone.
func appendLog(home config.Home) (*os.File, error) {
	if err := home.Ensure(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(home.ClientDir(), 0o700); err != nil {
		return nil, fmt.Errorf("create the folder of the client: %w", err)
	}
	f, err := os.OpenFile(home.HooksLog(), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the log of the hooks: %w", err)
	}
	return f, nil
}

// newLogger is the logger of a command writing to w, at the level of the configuration, or at info
// when the configuration names a level that does not exist.
func newLogger(w io.Writer, cfg config.Log) zerolog.Logger {
	log, err := logger.New(w, cfg.Level, cfg.Pretty)
	if err != nil {
		log, _ = logger.New(w, zerolog.LevelInfoValue, cfg.Pretty)
		log.Warn().Err(err).Msg("the log level is not one of debug, info, warn and error")
	}
	return log
}
