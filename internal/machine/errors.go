package machine

import (
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// serverError says why a call to server failed, with the exit code it stands for: a server out of
// reach is a problem of the machine, a server that refuses this machine, or what it was asked,
// refuses the command. What the server said of it is printable.
func serverError(err error, server string) error {
	err = printableError{err}
	switch {
	case errors.Is(err, client.ErrUnreachable) && server == localServer:
		return &cli.ExitError{Code: cli.ExitMachine, Err: fmt.Errorf(
			"%s is unreachable: pair this machine with a server with `remember join <code>`, or start the server of this machine: %w",
			server, err)}
	case errors.Is(err, client.ErrUnreachable):
		return &cli.ExitError{Code: cli.ExitMachine, Err: fmt.Errorf(
			"%s is unreachable, check the network and that the server runs: %w", server, err)}
	case errors.Is(err, transport.ErrUnpinnedServer):
		return &cli.ExitError{Code: cli.ExitRefused, Err: fmt.Errorf(
			"%s does not hold the key this machine pinned, nothing was sent to it: %w", server, err)}
	case errors.Is(err, client.ErrUnauthenticated):
		return &cli.ExitError{Code: cli.ExitRefused, Err: fmt.Errorf(
			"%s does not know this machine, pair it again with `remember join`: %w", server, err)}
	case errors.Is(err, client.ErrUnsupportedMode), errors.Is(err, client.ErrInvalidArgument),
		errors.Is(err, client.ErrBaseURLRefused), errors.Is(err, client.ErrBaseURLUnresolved):
		return &cli.ExitError{Code: cli.ExitRefused, Err: err}
	}
	return machineError(err)
}

// printableError is an error whose text is printable: the message an error of the server carries
// may hold anything.
type printableError struct{ err error }

func (e printableError) Error() string { return printable(e.err.Error()) }

func (e printableError) Unwrap() error { return e.err }

// machineErrors are the problems of the machine itself: its home folder, its key, its pairing,
// a socket of the server another user serves.
var machineErrors = []error{
	config.ErrInvalidHome,
	keystore.ErrInvalidKey,
	keystore.ErrKeyExposed,
	client.ErrInvalidPairing,
	client.ErrPairingExposed,
	client.ErrForeignServer,
}

// machineError is err with the exit code of a problem of the machine when it is one.
func machineError(err error) error {
	if isMachineError(err) {
		return &cli.ExitError{Code: cli.ExitMachine, Err: err}
	}
	return err
}

// isMachineError says whether err is a problem of the machine itself.
func isMachineError(err error) bool {
	for _, target := range machineErrors {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
