package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Serve answers the agent on transport, so that the tests reach the server through the in-memory
// transport of the SDK.
func (s *Server) Serve(ctx context.Context, transport sdk.Transport) error {
	return s.serve(ctx, transport)
}
