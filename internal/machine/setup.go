package machine

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/pkg/kit/cli"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

func setupCommand(deps Deps) *cobra.Command {
	var remove bool
	agents := deps.Agents
	names := agentNames(agents)
	cmd := &cobra.Command{
		Use:   "setup <agent>",
		Short: "Plug Remember into a coding agent (" + strings.Join(names, ", ") + "), or unplug it with --remove",
		Long: "Plug Remember into a coding agent: its hooks send the work of each session to the server and " +
			"bring back the memory, its MCP server gives the agent the tools search, get and remember, and the " +
			"agent's own memory is turned off. --remove puts back what setup changed, and only that.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: names,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			a, err := openAgent(agents, cfg.Home, args[0])
			if err != nil {
				return err
			}
			if err := cfg.Home.Ensure(); err != nil {
				return &cli.ExitError{Code: cli.ExitMachine, Err: err}
			}
			if remove {
				return uninstall(cmd, a)
			}
			return install(cmd, a, deps.program)
		},
	}
	cmd.Flags().BoolVar(&remove, "remove", false, "Put back what setup changed in the settings of the agent")
	return cmd
}

// agentNames are the names the command line knows the agents by.
func agentNames(agents []agent.New) []string {
	out := make([]string, 0, len(agents))
	for _, a := range agents {
		out = append(out, a(agent.Folders{}).Name())
	}
	return out
}

// openAgent returns the agent of name, its settings in the home folder of the user, or in the
// folder the user moved them to, what setup changed in them kept in home; an agent Remember does
// not know is refused.
func openAgent(agents []agent.New, home config.Home, name string) (agent.Agent, error) {
	user, err := kitconfig.Home()
	if err != nil {
		return nil, &cli.ExitError{Code: cli.ExitMachine, Err: err}
	}
	moved, err := config.LoadAgents()
	if err != nil {
		return nil, &cli.ExitError{Code: cli.ExitMachine, Err: err}
	}
	return findAgent(agents, agent.Folders{Home: user, Config: moved.Folder(name), State: home.Agents()}, name)
}

// findAgent returns the agent of name, its settings in folders; an agent Remember does not know is
// refused.
func findAgent(agents []agent.New, folders agent.Folders, name string) (agent.Agent, error) {
	made := make([]agent.Agent, 0, len(agents))
	for _, a := range agents {
		made = append(made, a(folders))
	}
	found, err := agent.NewRegistry(made).Get(name)
	if err != nil {
		return nil, &cli.ExitError{Code: cli.ExitRefused, Err: err}
	}
	return found, nil
}

// install installs Remember in the settings of the agent, with this very program.
func install(cmd *cobra.Command, a agent.Agent, executable func() (string, error)) error {
	program, err := thisProgram(executable, "run its setup")
	if err != nil {
		return err
	}
	change, err := a.Setup(cmd.Context(), agent.SetupOptions{Program: program})
	if err != nil {
		return settingsError("plug remember into "+a.Name(), err)
	}
	w := cmd.OutOrStdout()
	if !change.Changed() {
		return say(w, "Remember is already plugged into %s, with %s: nothing changed.\n", a.Name(), program)
	}
	if err := say(w, "Remember is plugged into %s: its hooks and its tools run %s, and the memory of %s is off.\n",
		a.Name(), program, a.Name()); err != nil {
		return err
	}
	return changed(w, a, change)
}

// thisProgram returns the path of this very program, for the agent to run: the path the system
// gives for it, cleaned, through no link Remember resolves itself, so that the program a
// `go install` puts at the same path in place of another is the one the agent runs next. A program
// `go run` built is refused, since it goes away with its temporary folder, and the agent with it:
// the refusal asks for `go install`, then for what then says.
func thisProgram(executable func() (string, error), then string) (string, error) {
	program, err := executable()
	if err != nil {
		return "", &cli.ExitError{Code: cli.ExitMachine, Err: fmt.Errorf("find the remember that runs: %w", err)}
	}
	program = filepath.Clean(program)
	if temporary(program) {
		return "", refuse(program + " is in the folder of temporary files, where `go run` builds a program that goes away " +
			"with it: install remember with `go install github.com/hubloo/remember@latest`, then " + then)
	}
	return program, nil
}

// temporary tells whether program is in the folder of temporary files, named as it is or through
// its links (/var and /private/var on macOS).
func temporary(program string) bool {
	tmp := kitconfig.TempDir()
	dirs := []string{tmp}
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		dirs = append(dirs, resolved)
	}
	for _, dir := range dirs {
		rel, err := filepath.Rel(dir, program)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// uninstall puts back what install changed in the settings of the agent.
func uninstall(cmd *cobra.Command, a agent.Agent) error {
	change, err := a.Remove(cmd.Context())
	if err != nil {
		return settingsError("unplug remember from "+a.Name(), err)
	}
	w := cmd.OutOrStdout()
	if !change.Changed() {
		return say(w, "Remember is not plugged into %s: nothing changed.\n", a.Name())
	}
	memory := "and the memory of " + a.Name() + " is as it was"
	if len(change.Left) > 0 {
		// Without the record of setup, what turns the memory off stays, for the person to set back.
		memory = "but nothing says what the memory of " + a.Name() + " was before setup, and what setup set to turn it off stays: " +
			strings.Join(change.Left, ", ")
	}
	if err := say(w, "Remember is unplugged from %s: its hooks and its tools are gone, %s.\n", a.Name(), memory); err != nil {
		return err
	}
	return changed(w, a, change)
}

// changed names the files a change wrote, and asks for the sessions that run to be restarted: an
// agent reads its settings when a session starts.
func changed(w io.Writer, a agent.Agent, change agent.Change) error {
	return say(w, "Changed %s.\nRestart the sessions of %s that run for them to see it.\n",
		strings.Join(change.Files, " and "), a.Name())
}

// settingsError is the failure of a change of the settings of an agent: an agent missing or too
// old, or settings the agent itself would not write, are a problem of the machine, which the
// person fixes before running it again.
func settingsError(what string, err error) error {
	err = fmt.Errorf("%s: %w", what, err)
	for _, problem := range []error{agent.ErrAgentNotFound, agent.ErrAgentTooOld, agent.ErrInvalidSettings} {
		if errors.Is(err, problem) {
			return &cli.ExitError{Code: cli.ExitMachine, Err: err}
		}
	}
	return err
}
