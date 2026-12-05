package hook

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/internal/capture/patterns"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/project/gitcli"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
	"github.com/hubloo/remember/pkg/kit/logger"
)

// defaultAgent is the agent whose hooks run when the command names none: the one Remember plugs
// into today, whose settings name no agent in the command of a hook.
const defaultAgent = "claude-code"

// maxLog is the size past which the log of the hooks starts again, the one before kept beside it.
const maxLog = 8 << 20

// environment is what a hook reads of the environment before anything else.
type environment struct {
	// Internal is set in the Claude Code the server runs its models in, whose hooks must not run:
	// they would send the work of the server back to it.
	Internal bool `env:"REMEMBER_INTERNAL"`
}

// Command returns `remember hook <moment>`, which the agent runs at each moment of a session with
// its event on the standard input. It exits 0 whatever happens, and writes nothing but the answer
// of the hook.
func Command() *cobra.Command {
	f := flags{agent: defaultAgent}
	cmd := &cobra.Command{
		Use:   "hook <moment>",
		Short: "Run the hook of a moment of a session, as the agent does",
		Long: "Run the hook of a moment of a session, as the agent does, with its event on the " +
			"standard input: session-start, user-message, action, turn-end or session-end.",
		Args: cobra.ArbitraryArgs,
		// The settings an older or a newer remember wrote never fail the agent.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, args []string) error {
			moment := ""
			if len(args) > 0 {
				moment = args[0]
			}
			execute(cmd.Context(), f, agent.Moment(moment), cmd.InOrStdin(), cmd.OutOrStdout())
			return nil
		},
	}
	cmd.Flags().StringVar(&f.agent, "agent", defaultAgent, "the agent that runs the hook")
	cmd.Flags().BoolVar(&f.async, "async", false, "the agent runs the hook without waiting for it")
	cmd.Flags().BoolVar(&f.local, "local", false, "the hook does the work of its moment on the machine alone")
	cmd.Flags().BoolVar(&f.watch, "watch", false, "the hook of a message the agent runs without waiting watches its recall")
	// A flag of a value the command does not take fails no more than an unknown one: the hook does
	// nothing.
	cmd.SetFlagErrorFunc(func(*cobra.Command, error) error { return nil })
	return cmd
}

// flags are the flags of the command: the agent that runs the hook, and how.
type flags struct {
	agent string
	async bool
	local bool
	watch bool
}

// execute runs the hook of moment as f says: nothing at all in the Claude Code of the server, else
// the hook, logged to the log of the hooks.
func execute(ctx context.Context, f flags, moment agent.Moment, in io.Reader, out io.Writer) {
	// A panic would end the process with a code the agent reads as a hook that failed: before the
	// log is open, there is nowhere to tell it.
	defer func() { _ = recover() }()
	env, err := kitconfig.Load[environment]()
	if err == nil && env.Internal {
		return
	}
	cfg, err := config.LoadClient()
	if err != nil {
		return
	}
	log, closeLog := openLog(cfg)
	defer closeLog()
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Error().Str("moment", string(moment)).Str("panic", fmt.Sprint(recovered)).Msg("hook failed")
		}
	}()
	hooks, err := wireHooks(cfg, f, log)
	if err != nil {
		log.Warn().Err(err).Str("moment", string(moment)).Msg("hook")
		return
	}
	hooks.Run(ctx, moment, in, out)
}

// openLog opens the log of the hooks, which starts again past maxLog; a log that cannot be opened
// logs nothing.
func openLog(cfg config.Client) (zerolog.Logger, func()) {
	nop := func() {}
	if err := cfg.Home.Ensure(); err != nil {
		return zerolog.Nop(), nop
	}
	if err := makePrivateDir(cfg.Home.ClientDir()); err != nil {
		return zerolog.Nop(), nop
	}
	path := cfg.Home.HooksLog()
	if info, err := os.Stat(path); err == nil && info.Size() > maxLog {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600) //nolint:gosec // the log of the folder of the client
	if err != nil {
		return zerolog.Nop(), nop
	}
	log, err := logger.New(f, cfg.Log.Level, cfg.Log.Pretty)
	if err != nil {
		log, _ = logger.New(f, "info", cfg.Log.Pretty)
	}
	return log, func() { _ = f.Close() }
}

// wireHooks is wire, which a test replaces.
var wireHooks = wire

// wire makes the hooks of the agent f names on this machine, run as f says. A client that cannot be made, such as one whose pairing does not read, leaves the hooks without a
// server, still queuing the turns. The client checks the version of the API of the server on the
// answer of its first call, at no cost of a request.
func wire(cfg config.Client, f flags, log zerolog.Logger) (*Hooks, error) {
	userHome, err := kitconfig.Home()
	if err != nil {
		return nil, fmt.Errorf("find the home folder: %w", err)
	}
	agents := agent.NewRegistry([]agent.Agent{claudecode.New(agent.Folders{Home: userHome})})
	a, err := agents.Get(f.agent)
	if err != nil {
		return nil, err
	}
	var server client.Client
	// A hook reads the key of the machine, and never makes one.
	server, err = client.New(cfg.Home, file.NewReadOnly(cfg.Home.ClientDir()))
	if err != nil {
		log.Warn().Err(err).Msg("make the client")
		server = unavailable{err: err}
	}
	return New(Parts{
		Agent:    a,
		Server:   server,
		Queue:    files.New(cfg.Home.Queue(), 0, log),
		Filter:   patterns.New(),
		Projects: project.NewIdentifier(gitcli.New(), userHome),
		Home:     cfg.Home,
		UserHome: userHome,
		Async:    f.async,
		Local:    f.local,
		Watch:    f.watch,
		Log:      log,
	}), nil
}
