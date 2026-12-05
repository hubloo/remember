package mcptest_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/mcp/mcptest"
	"github.com/hubloo/remember/internal/project"
)

var golang = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}

func TestFakePassesTheContract(t *testing.T) {
	mcptest.Run(t, func(*testing.T) mcp.Memory { return mcptest.NewFake() })
}

func TestFakePlacesAFactOfNoProjectWithTheUser(t *testing.T) {
	fake := mcptest.NewFake()
	done, err := fake.Remember(t.Context(), mcp.Fact{Statement: "The user prefers tabs.", Why: "The user said so."})
	require.NoError(t, err)

	hits, err := fake.Search(t.Context(), mcp.Query{Text: "tabs", Project: golang, Limit: 10})

	require.NoError(t, err)
	assert.Equal(t, []mcp.Hit{{
		Item: mcp.Item{ID: done.ID, Kind: "fact", Place: mcp.Place{Level: mcp.LevelUser}, Date: mcptest.Day},
		Line: "The user prefers tabs.",
	}}, hits)
	known, err := fake.Projects(t.Context())
	require.NoError(t, err)
	assert.Empty(t, known)
}

func TestFakeFindsTheFactsThatHoldTheMostWordsFirstThenTheNewest(t *testing.T) {
	fake := mcptest.NewFake()
	older, err := fake.Remember(t.Context(), mcp.Fact{Statement: "In this project, the queue is a file.", Project: golang})
	require.NoError(t, err)
	newer, err := fake.Remember(t.Context(), mcp.Fact{Statement: "In this project, the queue file is per session.", Project: golang})
	require.NoError(t, err)
	oneWord, err := fake.Remember(t.Context(), mcp.Fact{Statement: "In this project, a file is written once.", Project: golang})
	require.NoError(t, err)

	hits, err := fake.Search(t.Context(), mcp.Query{Text: "Queue file", Project: golang, Limit: 10})

	require.NoError(t, err)
	got := make([]mcp.ID, 0, len(hits))
	for _, hit := range hits {
		got = append(got, hit.ID)
	}
	assert.Equal(t, []mcp.ID{newer.ID, older.ID, oneWord.ID}, got)
	entries, err := fake.Get(t.Context(), []mcp.ID{newer.ID})
	require.NoError(t, err)
	assert.Equal(t, mcp.Place{Level: mcp.LevelProject, Name: "go"}, entries[0].Place)
}

func TestFakeEndsEveryCallWhoseContextEnded(t *testing.T) {
	fake := mcptest.NewFake()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := fake.Projects(ctx)
	require.ErrorIs(t, err, context.Canceled)
	_, err = fake.Get(ctx, []mcp.ID{1})
	require.ErrorIs(t, err, context.Canceled)
	_, err = fake.Remember(ctx, mcp.Fact{Statement: "The user prefers tabs."})
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, fake.Forget(ctx, 1), context.Canceled)
}
