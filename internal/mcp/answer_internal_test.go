package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func text(t *testing.T, result *sdk.CallToolResult) string {
	t.Helper()
	require.Len(t, result.Content, 1)
	content, ok := result.Content[0].(*sdk.TextContent)
	require.True(t, ok, "a text")
	return content.Text
}

func TestAnUnreachableServerTellsWhatDidNotHappen(t *testing.T) {
	var log bytes.Buffer
	s := &Server{log: zerolog.New(&log)}
	unreachable := fmt.Errorf("post /v1/facts: %w", ErrUnreachable)

	for c, want := range map[consequence]string{
		reading:    "the memory server is unreachable; nothing was read",
		writing:    "the memory server is unreachable; nothing was written",
		forgetting: "the memory server is unreachable; nothing was forgotten",
	} {
		result := s.failure(t.Context(), "remember", unreachable, c)

		assert.True(t, result.IsError)
		assert.Equal(t, want, text(t, result))
	}
	assert.Contains(t, log.String(), `"level":"warn"`)
	assert.Contains(t, log.String(), `"tool":"remember"`)
	assert.Contains(t, log.String(), "post /v1/facts: UNREACHABLE")
}

func TestAFailureOfTheMemoryTellsWhatMayHaveHappened(t *testing.T) {
	var log bytes.Buffer
	s := &Server{log: zerolog.New(&log)}
	failed := errors.New("INCOMPATIBLE_API")

	assert.Equal(t, "the memory failed (INCOMPATIBLE_API); nothing was read", text(t, s.failure(t.Context(), "search", failed, reading)))
	assert.Equal(t, "the memory failed (INCOMPATIBLE_API); it may be written or not: remembering it again is safe",
		text(t, s.failure(t.Context(), "remember", failed, writing)))
	assert.Equal(t, "the memory failed (INCOMPATIBLE_API); it may be forgotten or not: forgetting it again is safe",
		text(t, s.failure(t.Context(), "remember", failed, forgetting)))
	assert.True(t, s.failure(t.Context(), "get", failed, reading).IsError)
	assert.Contains(t, log.String(), `"level":"error"`)
	assert.Contains(t, log.String(), `"tool":"search"`)
}

func TestACallEndedByItsContextIsNoFailureOfTheMemory(t *testing.T) {
	var log bytes.Buffer
	s := &Server{log: zerolog.New(&log).Level(zerolog.InfoLevel)}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	result := s.failure(ctx, "search", fmt.Errorf("post /v1/search: %w", ctx.Err()), reading)

	assert.True(t, result.IsError)
	assert.Empty(t, log.String(), "logged at debug level at most")

	var debug bytes.Buffer
	(&Server{log: zerolog.New(&debug)}).failure(ctx, "search", ErrUnreachable, reading)
	assert.Contains(t, debug.String(), `"level":"debug"`)
}

func TestAnAnswerIsNotAnError(t *testing.T) {
	result := answer("new #95001")

	assert.False(t, result.IsError)
	assert.Equal(t, "new #95001", text(t, result))
}
