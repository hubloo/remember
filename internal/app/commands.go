package app

import (
	"github.com/spf13/cobra"
	"go.uber.org/fx"
)

// Commands are the commands of the server: serve.
func Commands() []*cobra.Command {
	return commands(system{})
}

func commands(sys system) []*cobra.Command {
	return []*cobra.Command{
		serveCommand(sys.serve),
	}
}

// system is what the commands reach outside their process, which their tests replace.
type system struct {
	// serve is added to the modules of the server, for a test to replace a module.
	serve []fx.Option
}
