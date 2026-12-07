package app

import (
	"io"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
)

// System is what the commands reach outside their process, as a test gives it.
type System struct {
	Serve        []fx.Option
	Autostart    func() (autostart.Autostart, error)
	Program      func() (string, error)
	Check        func(config.Server) error
	StartTimeout time.Duration
	Poll         time.Duration
	Admin        func(config.Home) (client.Admin, error)
	StatusPoll   time.Duration
	Terminal     func(r io.Reader) (int, bool)
	ReadHidden   func(fd int) ([]byte, error)
}

// CommandsOf are the commands of the server on s.
func CommandsOf(s System) []*cobra.Command {
	return commands(system{
		serve: s.Serve, autostart: s.Autostart, program: s.Program, check: s.Check,
		startTimeout: s.StartTimeout, poll: s.Poll, admin: s.Admin, statusPoll: s.StatusPoll, terminal: s.Terminal, readHidden: s.ReadHidden,
	})
}

// The messages of the log of the server.
const (
	StartingMessage  = startingMessage
	ListeningMessage = listeningMessage
	RunningMessage   = runningMessage
)

// Terminal is the terminal of the commands.
var Terminal = terminal

// OpenAutostart opens the Autostart of the system the program runs on.
var OpenAutostart = openAutostart

// OwnerOf is the owner of the account named name on host.
var OwnerOf = ownerOf

// NewOwner is the account the server runs under, on its host.
var NewOwner = newOwner

// NewLock returns the Lock of a home folder.
var NewLock = newLock

// WatchEmbedder watches the embedder of the server until it is ready.
var WatchEmbedder = watchEmbedder

// Size writes a number of bytes.
var Size = size

// WakeEnds returns a journal writer that wakes the work of the ends after each entry it writes.
var WakeEnds = wakeEnds
