package mcp

import (
	"context"
	"errors"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// answer is the text the agent reads as the result of its tool.
func answer(text string) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}
}

// refuse is the result of a call the tool refused or could not do: the agent reads why as the
// result of its tool, where a failure of the protocol would show it a broken server.
func refuse(text string) *sdk.CallToolResult {
	result := answer(text)
	result.IsError = true
	return result
}

// Consequence is what a failure of the memory means for what a tool was asked: when the server was
// out of reach, nothing reached it; when it failed on the way, the call may have done its work.
type Consequence struct {
	// Unreachable is what it means when nothing reached the server.
	Unreachable string
	// Failed is what it means when the server failed on the way.
	Failed string
}

var (
	// Reading is what a failure means for a search or a get.
	Reading = Consequence{Unreachable: "nothing was read", Failed: "nothing was read"}
	// Writing is what a failure means for a fact to remember.
	Writing = Consequence{Unreachable: "nothing was written", Failed: "it may be written or not: remembering it again is safe"}
	// Forgetting is what a failure means for an id to forget.
	Forgetting = Consequence{Unreachable: "nothing was forgotten", Failed: "it may be forgotten or not: forgetting it again is safe"}
)

// failure answers the agent when the memory failed, and logs the failure: the error says what
// failed, never what the tool carried (Memory).
func (s *Server) failure(ctx context.Context, tool string, err error, c Consequence) *sdk.CallToolResult {
	s.logFailure(ctx, tool, err)
	if errors.Is(err, ErrUnreachable) {
		return refuse("the memory server is unreachable; " + c.Unreachable)
	}
	return refuse(fmt.Sprintf("the memory failed (%v); %s", err, c.Failed))
}

// logFailure logs a failure of the memory at the level it deserves. A call the agent cancelled, or
// that the process stopping ended, is no failure of the memory.
func (s *Server) logFailure(ctx context.Context, tool string, err error) {
	switch {
	case ctx.Err() != nil:
		s.log.Debug().Str("tool", tool).Err(err).Msg("the call ended with its context")
	case errors.Is(err, ErrUnreachable):
		s.log.Warn().Str("tool", tool).Err(err).Msg("the memory server is unreachable")
	default:
		s.log.Error().Str("tool", tool).Err(err).Msg("the memory failed")
	}
}
