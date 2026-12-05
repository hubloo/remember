package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// adminTimeout bounds one call of the administration to the server of the machine.
const adminTimeout = 30 * time.Second

// pairCommand is `remember pair [name]`: it makes a pairing code for another machine of the owner,
// or of the person of that name, and prints it, the one time the server gives it.
func pairCommand(sys system) *cobra.Command {
	return &cobra.Command{
		Use:   "pair [name]",
		Short: "Make a one-time code that pairs a machine with the server",
		Long: "Make a pairing code for another machine of yours, or for the person of the name given,\n" +
			"whom the server creates when it knows nobody by it. The code is printed once: run\n" +
			"`remember join <code>` on the machine before it expires.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var name string
			if len(args) > 0 {
				name = args[0]
			}
			home, err := config.LoadHome()
			if err != nil {
				return refused(err)
			}
			ctx, cancel := withTimeout(cmd)
			defer cancel()
			issued, err := sys.admin(home).CreatePairing(ctx, &rememberv1.CreatePairingRequest{Person: name})
			if err != nil {
				return adminError("make a pairing code", err)
			}
			whose := "another machine of yours"
			if name != "" {
				whose = "a machine of " + name
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(),
				"To pair %s, run on it before %s, once:\n\n  remember join %s\n",
				whose, issued.GetExpiresAt().AsTime().Local().Format(time.TimeOnly), issued.GetCode())
			return nil
		},
	}
}

// usersCommand is `remember users`: the people of the server and their machines, or, with
// --remove-machine, the removal of a machine.
func usersCommand(sys system) *cobra.Command {
	var remove uint64
	cmd := &cobra.Command{
		Use:   "users",
		Short: "List the people of the server and their machines, or remove a machine",
		Long: "List the people of the server and the machines paired for each.\n\n" +
			"--remove-machine <id> removes a machine: its requests are refused from then on, and what\n" +
			"it sent stays in the memory of its person.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := config.LoadHome()
			if err != nil {
				return refused(err)
			}
			ctx, cancel := withTimeout(cmd)
			defer cancel()
			admin := sys.admin(home)
			if cmd.Flags().Changed("remove-machine") {
				if _, err := admin.RemoveMachine(ctx, &rememberv1.RemoveMachineRequest{MachineId: remove}); err != nil {
					return adminError("remove the machine "+strconv.FormatUint(remove, 10), err)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "The machine %d is removed: the server refuses its requests from now on.\n", remove)
				return nil
			}
			listed, err := admin.ListPeople(ctx, &rememberv1.ListPeopleRequest{})
			if err != nil {
				return adminError("list the people", err)
			}
			return printPeople(cmd, listed.GetPeople())
		},
	}
	cmd.Flags().Uint64Var(&remove, "remove-machine", 0, "remove the machine of this id, as the list gives it")
	return cmd
}

// printPeople writes people as a table: a line for each machine of each person, a line for a
// person without one.
func printPeople(cmd *cobra.Command, people []*rememberv1.AdminPerson) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "PERSON\tMACHINE\tID\tJOINED\tLAST SEEN")
	for _, p := range people {
		if len(p.GetMachines()) == 0 {
			_, _ = fmt.Fprintf(w, "%s\t-\t-\t-\t-\n", p.GetPerson().GetName())
		}
		for _, m := range p.GetMachines() {
			name, seen := m.GetName(), "never"
			if m.GetKeyId() == "" {
				name += " (the server)"
			}
			if m.GetLastSeenAt() != nil {
				seen = when(m.GetLastSeenAt().AsTime())
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", p.GetPerson().GetName(), name, m.GetId(), when(m.GetJoinedAt().AsTime()), seen)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("write the people: %w", err)
	}
	return nil
}

// when writes t to the minute, in the time zone of the machine.
func when(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04")
}

// adminError ends a command of the administration whose call to do failed with err: refused for
// what the server refuses as it is, failed otherwise, with what to do when it is not obvious. What
// the server answered is said once, its sentence and its code, without the route nor the status
// of the call.
func adminError(do string, err error) error {
	if answer, ok := errors.AsType[*client.Error](err); ok {
		err = answerError{answer: answer}
	} else if errors.Is(err, client.ErrUnreachable) {
		err = fmt.Errorf("the server does not answer on its socket (%w); is it running? `remember doctor` tells",
			client.ErrUnreachable)
	}
	err = fmt.Errorf("%s: %w", do, err)
	switch {
	case errors.Is(err, client.ErrNetworkOff):
		return refused(fmt.Errorf("%w; install it with `remember install --network mtls --public-url <url>` "+
			"to pair machines", err))
	case errors.Is(err, client.ErrPublicURLMissing):
		return refused(fmt.Errorf("%w; install the server again with the URL the machines reach it at: "+
			"`remember install --network mtls --public-url <url>`", err))
	case errors.Is(err, client.ErrInvalidArgument), errors.Is(err, client.ErrNotFound),
		errors.Is(err, client.ErrPayloadTooLarge):
		return refused(err)
	}
	return err
}

// answerError is an answer of the server that is an error, as a person reads it: the sentence of
// the server then its code, or its code alone.
type answerError struct{ answer *client.Error }

func (s answerError) Error() string {
	if s.answer.Message == "" {
		return s.answer.Code
	}
	return s.answer.Message + " (" + s.answer.Code + ")"
}

// Unwrap is the answer of the server, for errors.Is and errors.As.
func (s answerError) Unwrap() error { return s.answer }

// withTimeout returns the context of cmd bounded by adminTimeout.
func withTimeout(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	return context.WithTimeout(cmd.Context(), adminTimeout)
}
