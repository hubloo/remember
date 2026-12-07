// Package machine is the command line of a machine where one codes: the commands a person, or an
// agent, runs there. Each one runs, does its job and exits; nothing of them stays in the
// background.
package machine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// Deps are what the commands of a machine work with, which the program gives them.
type Deps struct {
	// Agents are the agents Remember plugs into.
	Agents []agent.New
	// Executable returns the path of this very program, which setup and plug plug into the agents:
	// os.Executable when nil.
	Executable func() (string, error)
	// Hostname returns the host name of this machine, which join names the machine after when
	// given no name: os.Hostname when nil.
	Hostname func() (string, error)
	// Terminal returns the descriptor of r when r is a terminal, where `remember credentials set`
	// reads the key without showing it: whether r is a file of a terminal when nil.
	Terminal func(r io.Reader) (int, bool)
	// ReadHidden reads a line from the terminal fd without showing it: term.ReadPassword when nil.
	ReadHidden func(fd int) ([]byte, error)
}

// program returns the path of this very program.
func (d Deps) program() (string, error) {
	executable := d.Executable
	if executable == nil {
		executable = os.Executable
	}
	return executable()
}

// hostname returns the host name of this machine.
func (d Deps) hostname() (string, error) {
	hostname := d.Hostname
	if hostname == nil {
		hostname = os.Hostname
	}
	return hostname()
}

// terminalOf returns the descriptor of r when r is a terminal.
func (d Deps) terminalOf(r io.Reader) (int, bool) {
	if d.Terminal != nil {
		return d.Terminal(r)
	}
	f, ok := r.(*os.File)
	if !ok {
		return 0, false
	}
	fd := int(f.Fd()) //nolint:gosec // a descriptor fits an int
	return fd, term.IsTerminal(fd)
}

// readHidden reads a line from the terminal fd without showing it.
func (d Deps) readHidden(fd int) ([]byte, error) {
	read := d.ReadHidden
	if read == nil {
		read = term.ReadPassword
	}
	return read(fd)
}

// Commands returns the commands of a machine.
func Commands(deps Deps) []*cobra.Command {
	return []*cobra.Command{
		joinCommand(deps),
		setupCommand(deps),
		plugCommand(deps),
		statusCommand(),
		mcpCommand(),
		searchCommand(),
		getCommand(),
		rememberCommand(),
		forgetCommand(),
		credentialsCommand(deps),
	}
}

// loadConfig reads the configuration of a command: a home folder the environment names wrong is a
// problem of the machine.
func loadConfig() (config.Client, error) {
	cfg, err := config.LoadClient()
	if err != nil {
		return config.Client{}, &cli.ExitError{Code: cli.ExitMachine, Err: err}
	}
	return cfg, nil
}

// say writes the lines of the answer of a command, printable: what they hold of the server, a
// record, a name, a message, never drives the terminal.
func say(w io.Writer, format string, args ...any) error {
	if _, err := io.WriteString(w, printable(fmt.Sprintf(format, args...))); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	return nil
}

// writeJSON writes v as one JSON document, on one line for a program, or indented for a person to
// read; without escaping the characters of HTML, which the commands of hooks may hold. JSON
// escapes the control characters of C0 itself; a text of the server it holds is printable first.
func writeJSON(w io.Writer, v any, indent bool) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	if indent {
		encoder.SetIndent("", "  ")
	}
	if err := encoder.Encode(v); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	return nil
}

// refuse is the end of a command that refuses what it was asked, saying why, printable.
func refuse(why string) error {
	return &cli.ExitError{Code: cli.ExitRefused, Err: errors.New(printable(why))}
}

// printable is text without the control characters of C0 and C1 but the newline and the tab: what
// a command prints of the server, which may hold any, never moves the cursor, colors the text,
// hides a link (OSC 8), writes the clipboard (OSC 52) or the title of the terminal. Invalid UTF-8
// reads as U+FFFD, so that no lone byte starts a sequence of C1 either.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}
