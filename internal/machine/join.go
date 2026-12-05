package machine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// joinBound is how long a join may take: a handshake and one request, across the network.
const joinBound = 30 * time.Second

// maxCode is the most join reads of its input for a code: a code is far shorter.
const maxCode = 4096

func joinCommand(deps Deps) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "join [<code>]",
		Short: "Pair this machine with the server of a pairing code, which `remember pair` prints on the server",
		Long: "Pair this machine with the server of a pairing code, which `remember pair` prints on the server: " +
			"the machine makes a new key of its own, which never leaves it, and the server registers it for the " +
			"person the code was made for. The code serves once, within 10 minutes. Without the code as an " +
			"argument, join reads it on its input, which the history of the shell does not keep.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			text, err := codeText(cmd, args)
			if err != nil {
				return err
			}
			// The code is parsed first, for its address to name the server in what goes wrong.
			code, err := client.ParseCode(text)
			if err != nil {
				return &cli.ExitError{Code: cli.ExitRefused, Err: err}
			}
			if name, err = machineName(name, deps.hostname); err != nil {
				return err
			}
			// A pairing this remember cannot read is the one the join replaces.
			before, err := client.ReadPairing(cfg.Home.ClientDir())
			unreadable := errors.Is(err, client.ErrInvalidPairing) || errors.Is(err, client.ErrUnsupportedMode)
			if err != nil && !errors.Is(err, client.ErrNotPaired) && !unreadable {
				return machineError(err)
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), joinBound)
			defer cancel()
			joined, err := join(ctx, cfg.Home, text, name)
			if err != nil {
				return joinError(err, shown(code.GetAddress()))
			}
			w := cmd.OutOrStdout()
			if err := say(w, "This machine joined the server at %s, as %s, for %s.\n",
				shown(joined.Server), shown(joined.Machine.Name), shown(joined.Person.Name)); err != nil {
				return err
			}
			switch {
			case unreadable:
				err = say(w, "It replaces the pairing this remember could not read.\n")
			case before.Server != "" && before.Server != joined.Server:
				err = say(w, "It no longer reaches the server at %s.\n", shown(before.Server))
			}
			if err != nil {
				return err
			}
			return say(w, "Next, plug Remember into your agent: remember setup %s\n", strings.Join(agentNames(deps.Agents), " or "))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "The name of this machine on the server: its host name when empty")
	return cmd
}

// codeText is the pairing code: the argument, or else the first line of the input, which the
// history of the shell does not keep.
func codeText(cmd *cobra.Command, args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}
	in := cmd.InOrStdin()
	if terminal(in) {
		if err := say(cmd.ErrOrStderr(), "Paste the code `remember pair` printed on the server, then press Enter: "); err != nil {
			return "", err
		}
	}
	line, err := bufio.NewReader(io.LimitReader(in, maxCode+1)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read the code on the input: %w", err)
	}
	if len(line) > maxCode {
		return "", refuse("the input holds no code: a code is far shorter")
	}
	text := strings.TrimSpace(line)
	if text == "" {
		return "", refuse("give the code `remember pair` printed on the server, as the argument or on the input")
	}
	return text, nil
}

// terminal tells whether in is a terminal, where a person types.
func terminal(in io.Reader) bool {
	f, ok := in.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// machineName is the name of this machine on the server: the one given, or the host name hostname
// returns, as the server would take it.
func machineName(given string, hostname func() (string, error)) (string, error) {
	name, flag := given, "give another with --name"
	if name == "" {
		host, err := hostname()
		if err != nil {
			return "", &cli.ExitError{Code: cli.ExitMachine, Err: fmt.Errorf("read the name of this machine, or give one with --name: %w", err)}
		}
		name, flag = host, "give one with --name"
	}
	if err := person.CheckMachineName(name); err != nil {
		return "", &cli.ExitError{Code: cli.ExitRefused, Err: fmt.Errorf("the name %q: %w; %s", name, err, flag)}
	}
	return name, nil
}

// join pairs this machine with the server of code under a key made for this join alone: a server
// never takes back the key of a machine it removed, so that a key used before may be refused for
// good. The key and the pairing of the machine stay as they are until the server takes the new
// key; then the new key is put in place, and its pairing last, which names the server that holds
// that key. When they cannot be, the folder of the join keeps them, and the error says where.
func join(ctx context.Context, home config.Home, code, name string) (client.Pairing, error) {
	if err := home.Ensure(); err != nil {
		return client.Pairing{}, err
	}
	dir := home.ClientDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return client.Pairing{}, fmt.Errorf("create the folder of the client: %w", err)
	}
	fresh, err := os.MkdirTemp(dir, ".join-")
	if err != nil {
		return client.Pairing{}, fmt.Errorf("make a folder for the new key of this machine: %w", err)
	}
	joined, err := client.Enroll(ctx, file.New(fresh), code, name)
	if err != nil {
		_ = os.RemoveAll(fresh)
		return client.Pairing{}, err
	}
	if err := commit(fresh, dir, joined); err != nil {
		return client.Pairing{}, &cli.ExitError{Code: cli.ExitMachine, Err: fmt.Errorf(
			"the server took the new key of this machine, which %s keeps with its pairing: move %s, %s and %s from it into %s: %w",
			fresh, file.KeyFile, file.CertificateFile, client.PairingFile, dir, err)}
	}
	_ = os.RemoveAll(fresh)
	return joined, nil
}

// commit puts the key the server took and its pairing in place in dir, from the folder of the join:
// the key and its certificate first, the pairing last.
func commit(fresh, dir string, joined client.Pairing) error {
	if err := client.WritePairing(fresh, joined); err != nil {
		return err
	}
	for _, f := range []string{file.KeyFile, file.CertificateFile, client.PairingFile} {
		if err := os.Rename(filepath.Join(fresh, f), filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("put %s in place: %w", f, err)
		}
	}
	return syncDir(dir)
}

// syncDir flushes the entries of a folder, so that the key put in place survives a power loss.
func syncDir(dir string) error {
	d, err := os.Open(filepath.Clean(dir))
	if err != nil {
		return fmt.Errorf("open the folder of the client: %w", err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync the folder of the client: %w", err)
	}
	return nil
}

// joinError says why a join failed, and what to do: a code refused calls for a new one, a server
// out of reach for a look at the network.
func joinError(err error, server string) error {
	switch {
	case errors.Is(err, client.ErrPairingRefused):
		return &cli.ExitError{Code: cli.ExitRefused, Err: fmt.Errorf(
			"%w: the code is wrong, used or expired: ask for a new one with `remember pair` on the server", client.ErrPairingRefused)}
	case errors.Is(err, client.ErrRateLimited):
		return &cli.ExitError{Code: cli.ExitRefused, Err: fmt.Errorf(
			"%w: the server at %s takes no more joins for now: try again in a minute", client.ErrRateLimited, server)}
	}
	return serverError(err, "the server at "+server)
}

// shownLimit is the most characters an answer shows of a name the server gave.
const shownLimit = 64

// shown is a name the server gave, or a pairing holds, as an answer shows it: on one line, each
// character not shown as itself replaced by ?, and cut past shownLimit characters.
func shown(name string) string {
	var b strings.Builder
	for i, r := range []rune(name) {
		if i == shownLimit {
			b.WriteString("…")
			break
		}
		if !unicode.IsPrint(r) {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}
