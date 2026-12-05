package machine

import (
	"errors"
	"fmt"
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

// memoryError says why a call of the memory failed, and what it means for what was asked, in the
// words of the tools.
func memoryError(err error, server string, c mcp.Consequence) error {
	if errors.Is(err, client.ErrUnreachable) {
		return serverError(fmt.Errorf("%w; %s", err, c.Unreachable), server)
	}
	return serverError(fmt.Errorf("%w; %s", err, c.Failed), server)
}
