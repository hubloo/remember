package mcp

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const getDescription = "Read the full text of what the memory holds under ids that search gave " +
	"(#1204 is 1204), several at once, whatever their kind."

// getLimit is the most identifiers one get reads: those of one search.
const getLimit = searchLimit

var getSchema = &jsonschema.Schema{
	Type: "object",
	Properties: map[string]*jsonschema.Schema{
		"ids": {
			Type:        "array",
			Items:       &jsonschema.Schema{Type: "integer", Minimum: new(1.0)},
			MinItems:    new(1),
			MaxItems:    new(getLimit),
			Description: "The ids to read.",
		},
	},
	Required:             []string{"ids"},
	AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
}

// getInput is what the agent gives get.
type getInput struct {
	IDs []ID `json:"ids"`
}

func (s *Server) addGet() {
	sdk.AddTool(s.server, &sdk.Tool{
		Name:        "get",
		Title:       "Read from the memory",
		Description: getDescription,
		InputSchema: getSchema,
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, s.get)
}

// get reads each identifier once, and answers them in the order the agent asked them.
func (s *Server) get(ctx context.Context, _ *sdk.CallToolRequest, in getInput) (*sdk.CallToolResult, any, error) {
	ids := distinct(in.IDs)
	found, err := s.memory.Get(ctx, ids)
	if err != nil {
		return s.failure(ctx, "get", err, reading), nil, nil
	}
	return answer(entries(ids, found)), nil, nil
}

// distinct keeps the first of each identifier, in order.
func distinct(ids []ID) []ID {
	seen := make(map[ID]bool, len(ids))
	out := make([]ID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
