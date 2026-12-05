package app

import (
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/autostart"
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
}

// CommandsOf are the commands of the server on s.
func CommandsOf(s System) []*cobra.Command {
	return commands(system{
		serve: s.Serve, autostart: s.Autostart, program: s.Program, check: s.Check,
		startTimeout: s.StartTimeout, poll: s.Poll,
	})
}

// The messages of the log of the server.
const (
	StartingMessage  = startingMessage
	ListeningMessage = listeningMessage
	RunningMessage   = runningMessage
)

// OpenAutostart opens the Autostart of the system the program runs on.
var OpenAutostart = openAutostart

// OwnerOf is the owner of the account named name on host.
var OwnerOf = ownerOf

// NewLock returns the Lock of a home folder.
var NewLock = newLock
