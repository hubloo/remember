package app

import (
	"github.com/spf13/cobra"
	"go.uber.org/fx"
)

// NewLock returns the Lock of a home folder.
var NewLock = newLock

// OwnerOf is the owner of the account named name on host.
var OwnerOf = ownerOf

// System is what the commands reach outside their process, as a test gives it.
type System struct {
	Serve []fx.Option
}

// CommandsOf are the commands of the server on s.
func CommandsOf(s System) []*cobra.Command {
	return commands(system{serve: s.Serve})
}

// The messages of the log of the server.
const (
	StartingMessage  = startingMessage
	ListeningMessage = listeningMessage
	RunningMessage   = runningMessage
)
