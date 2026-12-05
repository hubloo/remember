package mcp_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/mcp/mocks"
)

var written = time.Date(2026, 11, 30, 9, 41, 0, 0, time.UTC)

func TestSearchIsListedWithItsSchema(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	tool, schema := listed(t, session, "search")

	assert.Contains(t, tool.Description, "Search it before you guess")
	assert.True(t, tool.Annotations.ReadOnlyHint)
	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"query": {"type": "string", "minLength": 1, "description": "What you look for, in a few words."},
			"project": {"type": "string", "description": "Another project to search instead of the current one, by name, or \"all\" for every project."}
		},
		"required": ["query"],
		"additionalProperties": false
	}`, schema)
}

func TestSearchReadsTheProjectOfTheSession(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mcp.Query{Text: "sqlite driver", Project: here, Limit: 10}).Return([]mcp.Hit{
		{Item: mcp.Item{ID: 1204, Kind: "fact", Place: mcp.Place{Name: "remember"}, Date: written}, Line: "The driver is ncruces/go-sqlite3, without cgo"},
		{Item: mcp.Item{ID: 88, Kind: "fact", Place: mcp.Place{Level: mcp.LevelUser}, Date: written}, Line: "Prefers small commits"},
	}, nil).Once()
	session := connect(t, memory, zerolog.Nop())

	answer, isError := call(t, session, "search", map[string]any{"query": " sqlite driver "})

	assert.False(t, isError)
	assert.Equal(t, "#1204 (fact · remember · 2026-11-30) The driver is ncruces/go-sqlite3, without cgo\n"+
		"#88 (fact · user · 2026-11-30) Prefers small commits", answer)
}

func TestSearchReadsAnotherProjectOnRequest(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mcp.Query{Text: "queue", Project: here, In: "colony", Limit: 10}).
		Return([]mcp.Hit{{Item: mcp.Item{ID: 7, Kind: "entry", Place: mcp.Place{Name: "colony"}}, Line: "One queue per Mac"}}, nil).Once()
	memory.EXPECT().Search(mock.Anything, mcp.Query{Text: "queue", Project: here, In: mcp.AllProjects, Limit: 10}).
		Return([]mcp.Hit{{Item: mcp.Item{ID: 7, Kind: "entry", Place: mcp.Place{Name: "colony"}}, Line: "One queue per Mac"}}, nil).Once()
	session := connect(t, memory, zerolog.Nop())

	other, _ := call(t, session, "search", map[string]any{"query": "queue", "project": "colony"})
	all, _ := call(t, session, "search", map[string]any{"query": "queue", "project": " All "})

	assert.Equal(t, "#7 (entry · colony) One queue per Mac", other)
	assert.Equal(t, other, all)
}

func TestSearchSaysWhenItFoundNothing(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, nil).Times(2)
	session := connect(t, memory, zerolog.Nop())

	here, isError := call(t, session, "search", map[string]any{"query": "flaky test"})
	everywhere, _ := call(t, session, "search", map[string]any{"query": "flaky test", "project": "all"})

	assert.False(t, isError, "finding nothing is an answer")
	assert.Equal(t, `nothing found in this project; try other words, or project "all"`, here)
	assert.Equal(t, "nothing found in any project; try other words", everywhere)
}

func TestSearchInAnUnknownProjectGetsTheKnownOnes(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, fmt.Errorf("search: %w", mcp.ErrUnknownProject)).Once()
	memory.EXPECT().Projects(mock.Anything).Return([]string{"colony", "remember"}, nil).Once()
	session := connect(t, memory, zerolog.Nop())

	answer, isError := call(t, session, "search", map[string]any{"query": "queue", "project": "colonie"})

	assert.True(t, isError)
	assert.Equal(t, `no project named "colonie"; the projects the memory knows: colony, remember`, answer)
}

func TestSearchInAnUnknownProjectNamesItAloneWhenTheMemoryCannotListThem(t *testing.T) {
	var log bytes.Buffer
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, mcp.ErrUnknownProject).Once()
	memory.EXPECT().Projects(mock.Anything).Return(nil, mcp.ErrUnreachable).Once()
	session := connect(t, memory, zerolog.New(&log))

	answer, isError := call(t, session, "search", map[string]any{"query": "queue", "project": "colonie"})

	assert.True(t, isError)
	assert.Equal(t, `no project named "colonie"`, answer)
	assert.Contains(t, log.String(), `"level":"warn"`)
}

func TestSearchNeverFindsTheProjectOfTheSessionUnknown(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, mcp.ErrUnknownProject).Times(2)
	session := connect(t, memory, zerolog.Nop())

	for _, args := range []map[string]any{{"query": "queue"}, {"query": "queue", "project": "all"}} {
		answer, isError := call(t, session, "search", args)

		assert.True(t, isError, "%v", args)
		assert.Equal(t, "the memory failed (UNKNOWN_PROJECT); nothing was read", answer, "%v: a memory that broke its contract", args)
	}
}

func TestSearchRefusesWhatIsNoQuery(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	for _, args := range []map[string]any{
		{"query": "  \n"},
		{},
		{"query": ""},
		{"query": 12},
	} {
		answer, isError := call(t, session, "search", args)

		assert.True(t, isError, "%v", args)
		assert.NotEmpty(t, answer, "%v: says why", args)
	}
	blank, _ := call(t, session, "search", map[string]any{"query": " "})
	assert.Equal(t, "give a query: the words to look for", blank)
}

func TestSearchTellsWhenTheMemoryFails(t *testing.T) {
	var log bytes.Buffer
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, mcp.ErrUnreachable).Once()
	session := connect(t, memory, zerolog.New(&log))

	answer, isError := call(t, session, "search", map[string]any{"query": "a private detail"})

	assert.True(t, isError)
	assert.Equal(t, "the memory server is unreachable; nothing was read", answer)
	assert.Contains(t, log.String(), `"tool":"search"`)
	assert.NotContains(t, log.String(), "private detail", "the log holds nothing of the session")
}

func TestSearchCancelledByTheAgentIsNoFailureOfTheMemory(t *testing.T) {
	log := make(lines, 8)
	started := make(chan struct{})
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ mcp.Query) ([]mcp.Hit, error) {
		close(started)
		<-ctx.Done()
		return nil, fmt.Errorf("post /v1/search: %w", ctx.Err())
	}).Once()
	session := connect(t, memory, zerolog.New(log))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "search", Arguments: map[string]any{"query": "queue"}})
		done <- err
	}()

	<-started
	cancel()

	require.ErrorIs(t, wait(t, done), context.Canceled)
	line := receive(t, log)
	assert.Contains(t, line, `"level":"debug"`)
	assert.Contains(t, line, `"tool":"search"`)
}
