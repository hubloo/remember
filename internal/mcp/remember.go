package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const rememberDescription = "Write to the memory of the user, which every later session reads, on every machine. " +
	"Remember durable things as soon as you learn them, without waiting to be asked: a decision and its reason, " +
	"a preference of the user, a pitfall, how something works. Never a secret (a key, a token, a password), " +
	"nor what the repository already says, nor the progress of the task at hand. Give the statement and why. " +
	`The statement says whom it concerns ("The user prefers…", "In this project…"): the memory places it from ` +
	"what it says, for this project, its organization or the user. When a fact is wrong or stale, remember the " +
	"correction with replaces set to its id. To delete something for real, because the user asks or it is wrong " +
	"with nothing to replace it, give forget alone."

var rememberSchema = &jsonschema.Schema{
	Type: "object",
	Properties: map[string]*jsonschema.Schema{
		"statement": {
			Type:        "string",
			Description: "The fact, in one or a few sentences that say whom it concerns and need no context.",
		},
		"why": {
			Type:        "string",
			Description: "Why it matters: what it prevents or explains, who decided it.",
		},
		"replaces": {
			Type:        "integer",
			Minimum:     new(1.0),
			Description: "The id of the fact the statement corrects, which stops holding.",
		},
		"forget": {Type: "integer", Minimum: new(1.0), Description: "The id of what to delete for real, instead of a statement."},
	},
	PropertyOrder:        []string{"statement", "why", "replaces", "forget"},
	AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
}

// rememberInput is what the agent gives remember: a statement and why, or an identifier to forget.
// A why given with forget goes nowhere: forgetting keeps nothing of what it deletes.
type rememberInput struct {
	Statement string `json:"statement,omitempty"`
	Why       string `json:"why,omitempty"`
	Replaces  ID     `json:"replaces,omitempty"`
	Forget    ID     `json:"forget,omitempty"`
}

func (s *Server) addRemember() {
	sdk.AddTool(s.server, &sdk.Tool{
		Name:        "remember",
		Title:       "Remember or forget",
		Description: rememberDescription,
		InputSchema: rememberSchema,
		// Remembering a fact the memory knows, or forgetting one already gone, changes nothing.
		Annotations: &sdk.ToolAnnotations{DestructiveHint: new(true), IdempotentHint: true, OpenWorldHint: new(false)},
	}, s.remember)
}

// remember keeps a fact, which the memory places, or forgets an identifier: the one tool that writes,
// so that correcting a fact is remembering the correction.
func (s *Server) remember(ctx context.Context, _ *sdk.CallToolRequest, in rememberInput) (*sdk.CallToolResult, any, error) {
	statement, why := strings.TrimSpace(in.Statement), strings.TrimSpace(in.Why)
	switch {
	case in.Forget != 0 && (statement != "" || in.Replaces != 0):
		return refuse("give a statement to remember or an id to forget, not both"), nil, nil
	case in.Forget != 0:
		return s.forget(ctx, in.Forget), nil, nil
	case statement == "":
		return refuse("give a statement and why to remember it, or an id to forget"), nil, nil
	case why == "":
		return refuse("give why the statement is worth remembering"), nil, nil
	}
	done, err := s.memory.Remember(ctx, Fact{Statement: statement, Why: why, Replaces: in.Replaces, Project: s.project})
	if notAFact, ok := errors.AsType[*NotAFactError](err); ok && in.Replaces != 0 {
		return refuse(NotAFact(in.Replaces, notAFact.Kind)), nil, nil
	}
	if errors.Is(err, ErrNotFound) && in.Replaces != 0 {
		return refuse(Ref(in.Replaces) + " is not in the memory; nothing was written"), nil, nil
	}
	if err != nil {
		return s.failure(ctx, "remember", err, Writing), nil, nil
	}
	return answer(done.String()), nil, nil
}

func (s *Server) forget(ctx context.Context, id ID) *sdk.CallToolResult {
	err := s.memory.Forget(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return refuse(Ref(id) + " is not in the memory; nothing was forgotten")
	}
	if err != nil {
		return s.failure(ctx, "remember", err, Forgetting)
	}
	return answer(Forgotten(id))
}
