package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const searchDescription = "Search the memory of the user: decisions, preferences, pitfalls, how things work, " +
	"and what past sessions did, on every machine. Search it before you guess, explore at length, or ask the user " +
	"something a past session may know. It reads the current project and what holds for the user and the " +
	`organization; name another project, or "all", only to look beyond. Answers up to ten lines, ` +
	`"#id (kind · project · date) summary"; read the full text with get.`

var searchSchema = &jsonschema.Schema{
	Type: "object",
	Properties: map[string]*jsonschema.Schema{
		"query": {Type: "string", MinLength: new(1), Description: "What you look for, in a few words."},
		"project": {
			Type:        "string",
			Description: `Another project to search instead of the current one, by name, or "all" for every project.`,
		},
	},
	PropertyOrder:        []string{"query", "project"},
	Required:             []string{"query"},
	AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
}

// searchInput is what the agent gives search.
type searchInput struct {
	Query   string `json:"query"`
	Project string `json:"project,omitempty"`
}

func (s *Server) addSearch() {
	sdk.AddTool(s.server, &sdk.Tool{
		Name:        "search",
		Title:       "Search the memory",
		Description: searchDescription,
		InputSchema: searchSchema,
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, s.search)
}

// search reads the project of the session unless the agent names another one, and always what
// holds for the user and the organization, which the memory adds.
func (s *Server) search(ctx context.Context, _ *sdk.CallToolRequest, in searchInput) (*sdk.CallToolResult, any, error) {
	text := strings.TrimSpace(in.Query)
	if text == "" {
		return refuse("give a query: the words to look for"), nil, nil
	}
	query := Query{Text: text, Project: s.project, In: Scope(in.Project), Limit: SearchLimit}
	hits, err := s.memory.Search(ctx, query)
	// Only a project the agent named can be unknown: the memory searches the one of the session
	// even before it knows it, and fails otherwise.
	if errors.Is(err, ErrUnknownProject) && query.In != "" && query.In != AllProjects {
		return refuse(s.knownProjects(ctx, query.In)), nil, nil
	}
	if err != nil {
		return s.failure(ctx, "search", err, Reading), nil, nil
	}
	if len(hits) == 0 {
		return answer(NothingFound(query)), nil, nil
	}
	return answer(HitLines(hits)), nil, nil
}

// knownProjects answers a search in a project the memory does not know with the ones it knows, so
// that the agent picks the right name rather than guess again; with the name alone when the memory
// cannot list them.
func (s *Server) knownProjects(ctx context.Context, name string) string {
	known, err := s.memory.Projects(ctx)
	if err != nil {
		s.logFailure(ctx, "search", err)
		return UnknownProject(name)
	}
	return KnownProjects(name, known)
}

// Scope is the In of a query for the project named: none, one by its name, or AllProjects,
// however the word all is written.
func Scope(project string) string {
	project = strings.TrimSpace(project)
	if strings.EqualFold(project, AllProjects) {
		return AllProjects
	}
	return project
}
