package mcp_test

import (
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/mcp/mocks"
)

func TestGetIsListedWithItsSchema(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	tool, schema := listed(t, session, "get")

	assert.Contains(t, tool.Description, "several at once")
	assert.True(t, tool.Annotations.ReadOnlyHint)
	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"ids": {
				"type": "array",
				"items": {"type": "integer", "minimum": 1},
				"minItems": 1,
				"maxItems": 10,
				"description": "The ids to read."
			}
		},
		"required": ["ids"],
		"additionalProperties": false
	}`, schema)
}

func TestGetReadsEachIDInTheOrderAsked(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Get(mock.Anything, []mcp.ID{1204, 5, 88123}).Return([]mcp.Entry{
		{Item: mcp.Item{ID: 88123, Kind: "entry", Place: mcp.Place{Name: "remember"}, Date: written}, Text: "Moved the queue.\n\nOne file per session."},
		{
			Item: mcp.Item{ID: 1204, Kind: "fact", Place: mcp.Place{Level: mcp.LevelOrganization, Name: "acme"}, Date: written},
			Text: "Releases are tagged by hand.", Why: "The changelog needs a review.", ReplacedBy: 1300,
		},
	}, nil).Once()
	session := connect(t, memory, zerolog.Nop())

	answer, isError := call(t, session, "get", map[string]any{"ids": []int{1204, 5, 1204, 88123}})

	assert.False(t, isError)
	assert.Equal(t, "#1204 (fact · org acme · 2026-11-30 · replaced by #1300)\n"+
		"Releases are tagged by hand.\n"+
		"Why: The changelog needs a review.\n"+
		"---\n"+
		"#5 not found\n"+
		"---\n"+
		"#88123 (entry · remember · 2026-11-30)\n"+
		"Moved the queue.\n\nOne file per session.", answer)
}

func TestGetRefusesWhatAreNoIDs(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	for _, args := range []map[string]any{
		{},
		{"ids": []int{}},
		{"ids": []int{0}},
		{"ids": []string{"#1204"}},
		{"ids": []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}},
	} {
		answer, isError := call(t, session, "get", args)

		assert.True(t, isError, "%v", args)
		assert.NotEmpty(t, answer, "%v: says why", args)
	}
}

func TestGetTellsWhenTheMemoryFails(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Get(mock.Anything, []mcp.ID{12}).Return(nil, errors.New("INCOMPATIBLE_API")).Once()
	session := connect(t, memory, zerolog.Nop())

	answer, isError := call(t, session, "get", map[string]any{"ids": []int{12}})

	assert.True(t, isError)
	assert.Equal(t, "the memory failed (INCOMPATIBLE_API); nothing was read", answer)
}
