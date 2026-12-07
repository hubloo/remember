package machine

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// The commands of the tools print what the tools of an agent answer it, so that a person reads and
// writes the memory as the agent does: the same lines, the same entries, the same words for what
// the memory did.

func searchCommand() *cobra.Command {
	var in string
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search the memory, as the tool search of an agent does",
		Long: "Search the memory, as the tool search of an agent does: the project of the working folder, and " +
			"what holds for you and for its organization. --project names another project to search instead, or " +
			"all for every project. Prints up to ten lines, \"#id (kind · project · date) summary\"; " +
			"`remember get <id>` reads one in full.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.TrimSpace(strings.Join(args, " "))
			if text == "" {
				return refuse("give a query: the words to look for")
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			memory, server, err := openMemory(cfg.Home)
			if err != nil {
				return err
			}
			p, err := currentProject(cmd.Context())
			if err != nil {
				return &cli.ExitError{Code: cli.ExitMachine, Err: err}
			}
			query := mcp.Query{Text: text, Project: p, In: mcp.Scope(in), Limit: mcp.SearchLimit}
			hits, err := memory.Search(cmd.Context(), query)
			// Only a project the person named can be unknown: the memory searches the one of the
			// working folder even before it knows it.
			if errors.Is(err, mcp.ErrUnknownProject) && query.In != "" && query.In != mcp.AllProjects {
				known, err := memory.Projects(cmd.Context())
				if err != nil {
					return refuse(fmt.Sprintf("%v: %s", mcp.ErrUnknownProject, mcp.UnknownProject(query.In)))
				}
				return refuse(fmt.Sprintf("%v: %s", mcp.ErrUnknownProject, mcp.KnownProjects(query.In, known)))
			}
			if err != nil {
				return memoryError(err, server, mcp.Reading)
			}
			if len(hits) == 0 {
				return say(cmd.OutOrStdout(), "%s\n", mcp.NothingFound(query))
			}
			return say(cmd.OutOrStdout(), "%s\n", mcp.HitLines(hits))
		},
	}
	cmd.Flags().StringVar(&in, "project", "", `Another project to search instead of the one of the working folder, by name, or "all" for every project`)
	return cmd
}

func getCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>...",
		Short: "Read in full what the memory holds under ids, as the tool get of an agent does",
		Long: "Read in full what the memory holds under ids, as the tool get of an agent does: the ids " +
			"`remember search` prints, #1204 or 1204, up to " + strconv.Itoa(client.MaxGet) + " at once, whatever their kind. " +
			"Exits 2 when the memory holds none of them.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > client.MaxGet {
				return refuse(fmt.Sprintf("give at most %d ids at once", client.MaxGet))
			}
			ids, err := parseIDs(args)
			if err != nil {
				return err
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			memory, server, err := openMemory(cfg.Home)
			if err != nil {
				return err
			}
			found, err := memory.Get(cmd.Context(), ids)
			if err != nil {
				return memoryError(err, server, mcp.Reading)
			}
			if len(found) == 0 {
				return refuse(noneFound(ids))
			}
			return say(cmd.OutOrStdout(), "%s\n", mcp.Entries(ids, found))
		},
	}
}

func rememberCommand() *cobra.Command {
	var why, replaces string
	cmd := &cobra.Command{
		Use:   "remember <statement> --why <why> [--replaces <id>]",
		Short: "Write a fact to the memory, as the tool remember of an agent does",
		Long: "Write a fact to the memory, as the tool remember of an agent does, which every later session " +
			"reads, on every machine. The statement says whom it concerns (\"The user prefers…\", \"In this " +
			"project…\"): the memory places it from what it says, for the project of the working folder, its " +
			"organization or you. --why says what it prevents or explains; --replaces corrects a fact, which " +
			"stops holding. Never a secret: a key, a token, a password.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			statement := strings.TrimSpace(strings.Join(args, " "))
			fact := mcp.Fact{Statement: statement, Why: strings.TrimSpace(why)}
			switch {
			case fact.Statement == "":
				return refuse("give a statement and why to remember it")
			case fact.Why == "":
				return refuse("give why the statement is worth remembering, with --why")
			case replaces != "":
				id, err := parseID("--replaces", replaces)
				if err != nil {
					return err
				}
				fact.Replaces = id
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			memory, server, err := openMemory(cfg.Home)
			if err != nil {
				return err
			}
			if fact.Project, err = currentProject(cmd.Context()); err != nil {
				return &cli.ExitError{Code: cli.ExitMachine, Err: err}
			}
			done, err := memory.Remember(cmd.Context(), fact)
			if notAFact, ok := errors.AsType[*mcp.NotAFactError](err); ok && fact.Replaces != 0 {
				return refuse(mcp.NotAFact(fact.Replaces, notAFact.Kind))
			}
			if errors.Is(err, mcp.ErrNotFound) && fact.Replaces != 0 {
				return refuse(mcp.Ref(fact.Replaces) + " is not in the memory; nothing was written")
			}
			if err != nil {
				return memoryError(err, server, mcp.Writing)
			}
			return say(cmd.OutOrStdout(), "%s\n", done)
		},
	}
	cmd.Flags().StringVar(&why, "why", "", "Why it matters: what it prevents or explains, who decided it")
	cmd.Flags().StringVar(&replaces, "replaces", "", "The id of the fact the statement corrects, which stops holding")
	return cmd
}

func forgetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "forget <id>",
		Short: "Delete for real what the memory holds under an id, as the tool remember of an agent does",
		Long: "Delete for real what the memory holds under an id, #1204 or 1204, as the tool remember of an " +
			"agent does when it is given forget: nothing of it is kept, not even why. A fact that is wrong " +
			"with something to replace it is corrected with `remember remember --replaces` instead.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID("the argument", args[0])
			if err != nil {
				return err
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			memory, server, err := openMemory(cfg.Home)
			if err != nil {
				return err
			}
			err = memory.Forget(cmd.Context(), id)
			if errors.Is(err, mcp.ErrNotFound) {
				return refuse(mcp.Ref(id) + " is not in the memory; nothing was forgotten")
			}
			if err != nil {
				return memoryError(err, server, mcp.Forgetting)
			}
			return say(cmd.OutOrStdout(), "%s\n", mcp.Forgotten(id))
		},
	}
}

// noneFound refuses a get the memory found none of the ids of: a mistaken id, or one forgotten.
func noneFound(ids []mcp.ID) string {
	if len(ids) == 1 {
		return mcp.Ref(ids[0]) + " is not in the memory"
	}
	refs := make([]string, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, mcp.Ref(id))
	}
	return "none of " + strings.Join(refs, ", ") + " is in the memory"
}

// parseIDs reads ids as the tools write them, each one once, in order.
func parseIDs(texts []string) ([]mcp.ID, error) {
	ids := make([]mcp.ID, 0, len(texts))
	for i, text := range texts {
		id, err := parseID(fmt.Sprintf("argument %d", i+1), text)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// parseID reads an id as the tools write it, #1204, or as its number alone. A text that is no id
// is refused by the name of what gave it, never quoted: it may be a secret pasted in the wrong
// place.
func parseID(what, text string) (mcp.ID, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(text), "#"), 10, 64)
	if err != nil || n < 1 {
		return 0, refuse(what + " is no id: an id is a number from 1, such as 1204 or #1204")
	}
	return mcp.ID(n), nil
}

// memoryError says why a call of the memory failed, and what it means for what was asked, in the
// words of the tools.
func memoryError(err error, server string, c mcp.Consequence) error {
	if errors.Is(err, client.ErrUnreachable) {
		return serverError(fmt.Errorf("%w; %s", err, c.Unreachable), server)
	}
	return serverError(fmt.Errorf("%w; %s", err, c.Failed), server)
}
