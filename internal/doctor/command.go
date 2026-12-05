package doctor

import (
	"fmt"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
)

// Command is `remember doctor`: it checks this machine, and the server when its database is here,
// prints what each check found and how to fix it, and fails when a check fails. modules give what
// Module needs but the home folder: the Autostart, the KeyStore of the machine, the Ledger, the
// agents, the providers and the embedders.
func Command(modules ...fx.Option) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Say what is wrong with Remember on this machine, and how to fix it",
		Long: "Check this machine: the home folder of Remember, the agents and the setup of Remember in each,\n" +
			"the log of their hooks, its pairing and the server it reaches; and, when the server keeps its\n" +
			"memory here, the server: that it runs, that it starts with your session, its configuration, the\n" +
			"login of the program it runs its models with, its embedding model, its database and the work it\n" +
			"set aside. It changes nothing.\n" +
			"Each check says ok, warn or fail, what it found, and how to fix it.\n\n" +
			"Exit codes: 0 when no check fails, a warning included; 1 when one fails.",
		Args: cobra.NoArgs,
		// A check that fails is no misuse of the command.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			checks, err := assemble(modules)
			if err != nil {
				return err
			}
			return Print(cmd.OutOrStdout(), Run(cmd.Context(), checks))
		},
	}
}

// assemble returns the checks Module gives from modules and the home folder of the environment;
// the check of the home folder alone when there is no home folder to check the rest in.
func assemble(modules []fx.Option) (Checks, error) {
	home, err := config.LoadHome()
	if err != nil {
		return Checks{NewHomeCheck(home, err)}, nil
	}
	var checks Checks
	app := fx.New(fx.NopLogger, fx.Supply(home), fx.Options(modules...), Module, fx.Populate(&checks))
	if err := app.Err(); err != nil {
		return nil, fmt.Errorf("assemble the checks: %w", err)
	}
	return checks, nil
}
