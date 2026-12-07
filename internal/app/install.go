package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/pkg/kit/cli"
)

var (
	// ErrNotStarted is returned by install when the server it started could not start.
	ErrNotStarted = errors.New("NOT_STARTED")
	// ErrAnotherServer is returned by install when another server, started outside the session,
	// holds the home folder: the server installed exits at once.
	ErrAnotherServer = errors.New("ANOTHER_SERVER")
)

const (
	// installStartTimeout bounds the wait for the server to say it listens: the start of the
	// server and the throttle of launchd between two tries.
	installStartTimeout = 90 * time.Second
	// installPoll is how often the log is read while waiting.
	installPoll = 200 * time.Millisecond
)

// errorPrefix starts the line the program writes on its standard error, which the session appends
// to the log of the server, when the server fails.
const errorPrefix = "remember: "

// installCommand is `remember install`: it checks the configuration, makes the server start with
// the session of the account, now and at each login, waits for it to say it listens, then shows
// its embedder getting ready.
func installCommand(sys system) *cobra.Command {
	var (
		mode  string
		flags config.Network
	)
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Start the server with your session, now and at each login",
		Long: "Start the server with your session, now and at each login, and again whenever it fails.\n\n" +
			"The flags of the network win over the environment, which wins over the server installed\n" +
			"already, which wins over the configuration file: an install run again keeps the network of\n" +
			"the one before. What none gives stays for the file to decide.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags.Mode = config.NetworkMode(mode)
			return install(cmd.Context(), sys, flags, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&mode, "network", "", "how the server serves the machines: off or mtls (REMEMBER_NETWORK)")
	cmd.Flags().StringVar(&flags.Address, "address", "", "where the server listens for the machines, host:port (REMEMBER_ADDRESS)")
	cmd.Flags().StringVar(&flags.PublicURL, "public-url", "", "the https address the machines reach the server at (REMEMBER_PUBLIC_URL)")
	return cmd
}

func install(ctx context.Context, sys system, flags config.Network, out io.Writer) error {
	cfg, given, err := config.LoadInstall(flags, installedNetwork(ctx, sys))
	if err != nil {
		return refused(err)
	}
	if err := sys.check(cfg); err != nil {
		return refused(err)
	}
	program, err := sys.program()
	if err != nil {
		return fmt.Errorf("find the program that runs: %w", err)
	}
	server := autostart.Server{
		Program:   program,
		Home:      cfg.Home.Dir,
		Network:   string(given.Network.Mode),
		Address:   given.Network.Address,
		PublicURL: given.Network.PublicURL,
		Path:      given.Path,
	}
	a, err := sys.autostart()
	if err != nil {
		return exit(err)
	}
	log, err := tailOf(server.Log())
	if err != nil {
		return err
	}
	if err := a.Install(ctx, server); err != nil {
		return exit(fmt.Errorf("install the server: %w", err))
	}
	sayHowItStarts(ctx, a, out)
	waitCtx, cancel := context.WithTimeout(ctx, sys.startTimeout)
	defer cancel()
	listeners, err := waitListening(waitCtx, log, cfg.Network.Mode == config.NetworkMTLS, sys.poll)
	if err != nil && ctx.Err() != nil {
		// Ctrl-C stops the wait alone: the session starts the server all the same.
		_, _ = fmt.Fprintf(out, "The server goes on starting in the background: remember doctor tells how it stands; its log: %s\n",
			server.Log())
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w; its log: %s", err, server.Log())
	}
	for _, l := range listeners {
		_, _ = fmt.Fprintf(out, "It listens on %s\n", l)
	}
	if cfg.Network.PublicURL != "" && cfg.Network.Mode != config.NetworkOff {
		_, _ = fmt.Fprintf(out, "The machines reach it at %s\n", cfg.Network.PublicURL)
	}
	_, _ = fmt.Fprintf(out, "Its log: %s\n", server.Log())
	admin, err := sys.admin(cfg.Home)
	if err != nil {
		return refused(err)
	}
	return watchEmbedder(ctx, admin, sys.statusPoll, out)
}

// sayHowItStarts says how the session of the account starts the server a installed: with each
// login, or, for an account without a graphical session, as on a headless Mac reached over ssh,
// in its background session, which after a restart runs it again only once the account logs in.
func sayHowItStarts(ctx context.Context, a autostart.Autostart, out io.Writer) {
	if state, err := a.State(ctx); err == nil && state.Background {
		_, _ = fmt.Fprintf(out, "The server runs now, in the background session of this account (%s): after a restart, "+
			"it runs again only once the account logs in. After a restart, log in to the account and run "+
			"`remember install` again; logged in at the screen, the server then starts with the graphical session "+
			"(automatic login opens it at each boot, when FileVault is off).\n", state.Session)
		return
	}
	if where := a.Where(); where != "" {
		_, _ = fmt.Fprintf(out, "The server starts with your session: %s\n", where)
	}
}

// installedNetwork returns the settings of the network of the server the session starts already
// on the home folder, which an install run again keeps; none when no server is installed there, or
// when the system cannot tell, which the install says on its own later.
func installedNetwork(ctx context.Context, sys system) config.Network {
	home, err := config.LoadHome()
	if err != nil {
		return config.Network{}
	}
	a, err := sys.autostart()
	if err != nil {
		return config.Network{}
	}
	state, err := a.State(ctx)
	if err != nil || !state.Installed || filepath.Clean(state.Server.Home) != home.Dir {
		return config.Network{}
	}
	return config.Network{
		Mode: config.NetworkMode(state.Server.Network), Address: state.Server.Address, PublicURL: state.Server.PublicURL,
	}
}

// logLine is what install reads of a line of the log of the server.
type logLine struct {
	Message  string `json:"message"`
	Listener string `json:"listener"`
	Address  string `json:"address"`
}

// waitListening reads the lines log gains until a process of the server says it started, every
// module of it, and returns the addresses it said it listens on: its socket, and the network too
// when network is set. It fails as soon as the log says that process could not start, or found
// another server on its home folder, and when ctx ends. What the log holds before a process says
// it starts is the stop of the server it replaces.
func waitListening(ctx context.Context, log *tail, network bool, poll time.Duration) ([]string, error) {
	var (
		starting, started bool
		socket, machine   string
	)
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		lines, err := log.lines()
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			if failure, ok := strings.CutPrefix(line, errorPrefix); ok {
				if starting {
					return nil, fmt.Errorf("the server could not start: %s: %w", failure, ErrNotStarted)
				}
				continue
			}
			var entry logLine
			if json.Unmarshal([]byte(line), &entry) != nil {
				continue
			}
			switch {
			case entry.Message == startingMessage:
				starting, started, socket, machine = true, false, "", ""
			case !starting:
			case entry.Message == startedMessage:
				started = true
			case entry.Message == runningMessage:
				return nil, &cli.ExitError{Code: cli.ExitMachine, Err: fmt.Errorf(
					"another server, started outside the session, runs on the home folder: stop it, then install again: %w",
					ErrAnotherServer)}
			case entry.Message == listeningMessage && entry.Listener == "socket":
				socket = entry.Address
			case entry.Message == listeningMessage && entry.Listener == "network":
				machine = entry.Address
			}
		}
		if started {
			return listening(socket, machine, network)
		}
		select {
		case <-ctx.Done():
			return nil, &cli.ExitError{Code: cli.ExitGaveUp, Err: fmt.Errorf(
				"the server is installed, but did not say it listens (%w)", context.Cause(ctx))}
		case <-ticker.C:
		}
	}
}

// listening returns the addresses a server that started listens on: its socket, and the network
// of machine when network is set. A server that started without them would not serve its machines.
func listening(socket, machine string, network bool) ([]string, error) {
	switch {
	case socket == "":
		return nil, fmt.Errorf("the server started without its socket: %w", ErrNotStarted)
	case !network:
		return []string{socket}, nil
	case machine == "":
		return nil, fmt.Errorf("the server started without its network: %w", ErrNotStarted)
	}
	return []string{socket, machine}, nil
}

// uninstallCommand is `remember uninstall`: it stops the server and no longer starts it with the
// session. The home folder keeps the memory.
func uninstallCommand(sys system) *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the server and no longer start it with your session",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := sys.autostart()
			if err != nil {
				return exit(err)
			}
			state, err := a.State(cmd.Context())
			if err != nil {
				return exit(fmt.Errorf("look for the server: %w", err))
			}
			out := cmd.OutOrStdout()
			if !state.Installed && !state.Loaded {
				_, _ = fmt.Fprintln(out, "The server is not installed.")
				return nil
			}
			if err := a.Uninstall(cmd.Context()); err != nil {
				return exit(fmt.Errorf("uninstall the server: %w", err))
			}
			_, _ = fmt.Fprintln(out, "The server is stopped, and no longer starts with your session.")
			if state.Server.Home != "" {
				_, _ = fmt.Fprintf(out, "Its home folder keeps the memory: %s\n", state.Server.Home)
			}
			return nil
		},
	}
}
