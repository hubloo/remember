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

// consequence is what a failure of the memory means for what a tool was asked: when the server was
// out of reach, nothing reached it; when it failed on the way, the call may have done its work.
type consequence struct {
	unreachable string
	failed      string
}

var (
	reading    = consequence{unreachable: "nothing was read", failed: "nothing was read"}
	writing    = consequence{unreachable: "nothing was written", failed: "it may be written or not: remembering it again is safe"}
	forgetting = consequence{unreachable: "nothing was forgotten", failed: "it may be forgotten or not: forgetting it again is safe"}
)

// failure answers the agent when the memory failed, and logs the failure: the error says what
// failed, never what the tool carried (Memory).
func (s *Server) failure(ctx context.Context, tool string, err error, c consequence) *sdk.CallToolResult {
	s.logFailure(ctx, tool, err)
	if errors.Is(err, ErrUnreachable) {
		return refuse("the memory server is unreachable; " + c.unreachable)
	}
	return refuse(fmt.Sprintf("the memory failed (%v); %s", err, c.failed))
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
