package client_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/client/mocks"
	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// matching matches a request equal to want.
func matching[M proto.Message](want M) any {
	return mock.MatchedBy(func(got M) bool { return proto.Equal(want, got) })
}

// bounded matches a context that ends within bound.
func bounded(bound time.Duration) any {
	return mock.MatchedBy(func(ctx context.Context) bool {
		deadline, ok := ctx.Deadline()
		return ok && time.Until(deadline) <= bound
	})
}

var (
	here      = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	hereRef   = &rememberv1.ProjectRef{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	otherRef  = &rememberv1.ProjectRef{Key: "github.com/hubloo/remember", Organization: "github.com/hubloo", Name: "remember"}
	folderRef = &rememberv1.ProjectRef{Key: "folder:notes", Name: "notes"}
)

func TestSearchLooksWhereTheQueryAsks(t *testing.T) {
	for _, tc := range []struct {
		query mcp.Query
		want  *rememberv1.SearchRequest
	}{
		{
			query: mcp.Query{Text: "queue", Project: here, Limit: 10},
			want:  &rememberv1.SearchRequest{Project: hereRef, Query: "queue", Scope: rememberv1.SearchScope_SEARCH_SCOPE_CURRENT},
		},
		{
			query: mcp.Query{Text: "queue", Project: here, In: mcp.AllProjects, Limit: 10},
			want:  &rememberv1.SearchRequest{Project: hereRef, Query: "queue", Scope: rememberv1.SearchScope_SEARCH_SCOPE_ALL},
		},
		{
			query: mcp.Query{Text: "queue", Project: here, In: "remember", Limit: 10},
			want:  &rememberv1.SearchRequest{Project: hereRef, Query: "queue", Scope: rememberv1.SearchScope_SEARCH_SCOPE_NAMED, ProjectName: "remember"},
		},
		{
			query: mcp.Query{Text: "queue", Limit: 10},
			want:  &rememberv1.SearchRequest{Query: "queue", Scope: rememberv1.SearchScope_SEARCH_SCOPE_CURRENT},
		},
	} {
		c := mocks.NewClient(t)
		c.EXPECT().Search(bounded(15*time.Second), matching(tc.want)).Return(&rememberv1.SearchResponse{}, nil).Once()

		hits, err := client.NewMemory(c).Search(t.Context(), tc.query)

		require.NoError(t, err)
		assert.Empty(t, hits)
	}
}

func TestSearchReadsEachHitAsTheToolsShowIt(t *testing.T) {
	at := timestamppb.New(time.Date(2026, 12, 3, 23, 30, 0, 0, time.UTC))
	c := mocks.NewClient(t)
	c.EXPECT().Search(mock.Anything, mock.Anything).Return(&rememberv1.SearchResponse{Results: []*rememberv1.SearchResult{
		{Id: 1, Kind: rememberv1.Kind_KIND_JOURNAL_ENTRY, Level: rememberv1.Level_LEVEL_PROJECT, Project: hereRef, CreatedAt: at, Line: "an entry"},
		{Id: 2, Kind: rememberv1.Kind_KIND_SESSION_SUMMARY, Level: rememberv1.Level_LEVEL_USER, Line: "a summary"},
		{Id: 3, Kind: rememberv1.Kind_KIND_THREAD, Level: rememberv1.Level_LEVEL_UNSPECIFIED, Project: folderRef, Line: "a thread"},
		{Id: 4, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_ORGANIZATION, Project: otherRef, Line: "a fact"},
		{Id: 5, Kind: rememberv1.Kind(99), Level: rememberv1.Level_LEVEL_UNSPECIFIED, Line: "a kind of a newer server"},
		{Id: 6, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_PROJECT, Project: &rememberv1.ProjectRef{Key: "folder:x"}, Line: "a project without a name"},
	}}, nil).Once()

	hits, err := client.NewMemory(c).Search(t.Context(), mcp.Query{Text: "queue", Project: here, Limit: 10})

	require.NoError(t, err)
	require.Len(t, hits, 6)
	assert.Equal(t, mcp.Hit{Item: mcp.Item{ID: 1, Kind: "entry", Place: mcp.Place{Level: mcp.LevelProject, Name: "go"}, Date: at.AsTime().Local()}, Line: "an entry"}, hits[0])
	assert.Same(t, time.Local, hits[0].Date.Location(), "the local time of the machine")
	assert.Equal(t, mcp.Hit{Item: mcp.Item{ID: 2, Kind: "summary", Place: mcp.Place{Level: mcp.LevelUser}}, Line: "a summary"}, hits[1])
	assert.Equal(t, mcp.Place{Level: mcp.LevelProject, Name: "notes"}, hits[2].Place)
	assert.Equal(t, "thread", hits[2].Kind)
	assert.Equal(t, mcp.Place{Level: mcp.LevelOrganization, Name: "github.com/hubloo"}, hits[3].Place)
	assert.Equal(t, "fact", hits[3].Kind)
	assert.Equal(t, mcp.Item{ID: 5, Place: mcp.Place{Level: mcp.LevelUser}}, hits[4].Item)
	assert.Equal(t, mcp.Place{Level: mcp.LevelProject, Name: "folder:x"}, hits[5].Place)
}

func TestSearchAnswersAtMostTheLimit(t *testing.T) {
	results := []*rememberv1.SearchResult{{Id: 1}, {Id: 2}, {Id: 3}}
	c := mocks.NewClient(t)
	c.EXPECT().Search(mock.Anything, mock.Anything).Return(&rememberv1.SearchResponse{Results: results}, nil).Twice()
	memory := client.NewMemory(c)

	limited, err := memory.Search(t.Context(), mcp.Query{Text: "queue", Limit: 2})
	require.NoError(t, err)
	unlimited, err := memory.Search(t.Context(), mcp.Query{Text: "queue"})
	require.NoError(t, err)

	assert.Len(t, limited, 2)
	assert.Len(t, unlimited, 3)
}

func TestSearchInANameOfNoneOrSeveralProjectsIsUnknown(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer *rememberv1.SearchResponse
	}{
		{name: "told, with the projects of the person", answer: &rememberv1.SearchResponse{UnknownProject: true, KnownProjects: []*rememberv1.ProjectRef{hereRef}}},
		{name: "told, to a person without projects", answer: &rememberv1.SearchResponse{UnknownProject: true}},
		{name: "untold, by a server answering the projects alone", answer: &rememberv1.SearchResponse{KnownProjects: []*rememberv1.ProjectRef{hereRef}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := mocks.NewClient(t)
			c.EXPECT().Search(mock.Anything, mock.Anything).Return(tc.answer, nil).Once()

			hits, err := client.NewMemory(c).Search(t.Context(), mcp.Query{Text: "queue", Project: here, In: "nothing"})

			require.ErrorIs(t, err, mcp.ErrUnknownProject)
			assert.Empty(t, hits)
		})
	}
}

func TestSearchInAKnownProjectThatFindsNothingIsNoUnknownProject(t *testing.T) {
	c := mocks.NewClient(t)
	c.EXPECT().Search(mock.Anything, mock.Anything).Return(&rememberv1.SearchResponse{}, nil).Once()

	hits, err := client.NewMemory(c).Search(t.Context(), mcp.Query{Text: "queue", Project: here, In: "remember"})

	require.NoError(t, err)
	assert.Empty(t, hits)
}

func TestProjectsListsTheProjectsOfThePersonFromTheirRoute(t *testing.T) {
	known := []*rememberv1.ProjectRef{
		otherRef, hereRef, {Key: "gitlab.com/golang/go", Organization: "gitlab.com/golang", Name: "go"}, folderRef, {Key: "folder:"},
	}
	c := mocks.NewClient(t)
	c.EXPECT().ListProjects(bounded(15*time.Second), matching(&rememberv1.ListProjectsRequest{})).
		Return(&rememberv1.ListProjectsResponse{Projects: known}, nil).Once()

	names, err := client.NewMemory(c).Projects(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []string{"folder:", "github.com/golang/go", "gitlab.com/golang/go", "notes", "remember"}, names,
		"a name two projects share names neither: their keys do")
}

func TestProjectsListsNoneForAPersonWithoutProjects(t *testing.T) {
	c := mocks.NewClient(t)
	c.EXPECT().ListProjects(mock.Anything, mock.Anything).Return(&rememberv1.ListProjectsResponse{}, nil).Once()

	names, err := client.NewMemory(c).Projects(t.Context())

	require.NoError(t, err)
	assert.Empty(t, names)
}

func TestTheMemoryTellsTheToolsWhenNothingReachedTheServer(t *testing.T) {
	unreachable := fmt.Errorf("POST /v1/search: %w: dial", client.ErrUnreachable)
	c := mocks.NewClient(t)
	c.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, unreachable)
	c.EXPECT().ListProjects(mock.Anything, mock.Anything).Return(nil, unreachable)
	c.EXPECT().Get(mock.Anything, mock.Anything).Return(nil, unreachable)
	c.EXPECT().Remember(mock.Anything, mock.Anything).Return(nil, unreachable)
	c.EXPECT().Forget(mock.Anything, mock.Anything).Return(nil, unreachable)
	memory := client.NewMemory(c)

	_, search := memory.Search(t.Context(), mcp.Query{Text: "queue"})
	_, projects := memory.Projects(t.Context())
	_, get := memory.Get(t.Context(), []mcp.ID{1})
	_, remember := memory.Remember(t.Context(), mcp.Fact{Statement: "a fact"})
	forget := memory.Forget(t.Context(), 1)

	for name, err := range map[string]error{"search": search, "projects": projects, "get": get, "remember": remember, "forget": forget} {
		require.ErrorIs(t, err, mcp.ErrUnreachable, name)
		require.ErrorIs(t, err, client.ErrUnreachable, name)
		assert.Equal(t, unreachable.Error(), err.Error(), name)
	}
}

func TestTheMemoryPassesOnAnyOtherFailure(t *testing.T) {
	failed := &client.Error{Status: 404, Code: "NOT_FOUND"}
	c := mocks.NewClient(t)
	c.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, failed)
	c.EXPECT().Get(mock.Anything, mock.Anything).Return(nil, failed)

	_, search := client.NewMemory(c).Search(t.Context(), mcp.Query{Text: "queue"})
	_, get := client.NewMemory(c).Get(t.Context(), []mcp.ID{1})

	for name, err := range map[string]error{"search": search, "get": get} {
		require.ErrorIs(t, err, client.ErrNotFound, name)
		require.NotErrorIs(t, err, mcp.ErrNotFound, "a route not found is no record not found")
	}
}

func TestGetReadsTheIdsInBatchesOfTheLimitOfTheRoute(t *testing.T) {
	ids := []mcp.ID{0, -1, 3, 3}
	for id := range mcp.ID(120) {
		ids = append(ids, id+10)
	}
	var batches [][]uint64
	c := mocks.NewClient(t)
	c.EXPECT().Get(bounded(15*time.Second), mock.Anything).RunAndReturn(func(_ context.Context, req *rememberv1.GetRequest) (*rememberv1.GetResponse, error) {
		batches = append(batches, req.GetIds())
		return &rememberv1.GetResponse{Records: []*rememberv1.Record{{Id: req.GetIds()[0], Kind: rememberv1.Kind_KIND_FACT, Text: "a fact", ReplacedBy: 7}}}, nil
	}).Times(3)

	entries, err := client.NewMemory(c).Get(t.Context(), ids)

	require.NoError(t, err)
	require.Len(t, batches, 3)
	assert.Equal(t, []int{50, 50, 21}, []int{len(batches[0]), len(batches[1]), len(batches[2])})
	assert.Equal(t, uint64(3), batches[0][0], "the ids no record bears left out, and each id once")
	require.Len(t, entries, 3)
	assert.Equal(t, mcp.Entry{
		Item: mcp.Item{ID: 3, Kind: "fact", Place: mcp.Place{Level: mcp.LevelUser}}, Text: "a fact", ReplacedBy: 7,
	}, entries[0])
}

func TestGetOfNoIdAsksNothing(t *testing.T) {
	entries, err := client.NewMemory(mocks.NewClient(t)).Get(t.Context(), []mcp.ID{0})

	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestRememberSendsTheFactAndSaysWhatBecameOfIt(t *testing.T) {
	for _, tc := range []struct {
		answer *rememberv1.RememberResponse
		want   mcp.Remembered
	}{
		{&rememberv1.RememberResponse{Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_NEW, Id: 5}, mcp.Remembered{ID: 5}},
		{&rememberv1.RememberResponse{Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_KNOWN, Id: 4}, mcp.Remembered{ID: 4, Known: true}},
		{&rememberv1.RememberResponse{Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_REPLACED, Id: 6, ReplacedId: 4}, mcp.Remembered{ID: 6, Replaced: 4}},
	} {
		c := mocks.NewClient(t)
		c.EXPECT().Remember(bounded(2*time.Minute), matching(&rememberv1.RememberRequest{
			Project: hereRef, Statement: "The tests run with go test.", Why: "It is the tool.", Replaces: 4,
		})).Return(tc.answer, nil).Once()

		got, err := client.NewMemory(c).Remember(t.Context(), mcp.Fact{
			Statement: "The tests run with go test.", Why: "It is the tool.", Replaces: 4, Project: here,
		})

		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
}

func TestRememberAndForgetOfARecordTheServerDoesNotHoldFindNothing(t *testing.T) {
	missing := &client.Error{Status: 404, Code: "NOT_FOUND"}
	c := mocks.NewClient(t)
	c.EXPECT().Remember(mock.Anything, mock.Anything).Return(nil, missing).Once()
	c.EXPECT().Forget(bounded(30*time.Second), matching(&rememberv1.ForgetRequest{Id: 9})).Return(nil, missing).Once()
	memory := client.NewMemory(c)

	_, remember := memory.Remember(t.Context(), mcp.Fact{Statement: "a fact", Replaces: 9})
	forget := memory.Forget(t.Context(), 9)
	_, below := memory.Remember(t.Context(), mcp.Fact{Statement: "a fact", Replaces: -1})
	zero := memory.Forget(t.Context(), 0)

	for name, err := range map[string]error{"remember": remember, "forget": forget, "a replaces below zero": below, "forget zero": zero} {
		require.ErrorIs(t, err, mcp.ErrNotFound, name)
	}
	require.ErrorIs(t, forget, client.ErrNotFound)
}

func TestRememberOfAReplacesThatNamesNoFactSaysWhatItNames(t *testing.T) {
	for kind, want := range map[rememberv1.Kind]string{
		rememberv1.Kind_KIND_THREAD:          "thread",
		rememberv1.Kind_KIND_SESSION_SUMMARY: "summary",
		rememberv1.Kind_KIND_JOURNAL_ENTRY:   "entry",
		rememberv1.Kind(99):                  "",
	} {
		c := mocks.NewClient(t)
		c.EXPECT().Remember(mock.Anything, mock.Anything).Return(nil, &client.Error{Status: 404, Code: "NOT_FOUND", Kind: kind}).Once()

		_, err := client.NewMemory(c).Remember(t.Context(), mcp.Fact{Statement: "a fact", Replaces: 46})

		notAFact, ok := errors.AsType[*mcp.NotAFactError](err)
		require.True(t, ok, kind)
		assert.Equal(t, want, notAFact.Kind, kind)
		require.NotErrorIs(t, err, mcp.ErrNotFound, kind)
		require.ErrorIs(t, err, client.ErrNotFound, kind)
	}
}

func TestRememberOfAReplacesTheServerNamesNoOtherKindOfIsNotFound(t *testing.T) {
	for name, answer := range map[string]error{
		"no kind":      &client.Error{Status: 404, Code: "NOT_FOUND"},
		"a fact":       &client.Error{Status: 404, Code: "NOT_FOUND", Kind: rememberv1.Kind_KIND_FACT},
		"no NOT_FOUND": &client.Error{Status: 400, Code: "INVALID_ARGUMENT", Kind: rememberv1.Kind_KIND_THREAD},
	} {
		c := mocks.NewClient(t)
		c.EXPECT().Remember(mock.Anything, mock.Anything).Return(nil, answer).Once()

		_, err := client.NewMemory(c).Remember(t.Context(), mcp.Fact{Statement: "a fact", Replaces: 46})

		_, notAFact := errors.AsType[*mcp.NotAFactError](err)
		assert.False(t, notAFact, name)
	}
}

func TestForgetForgets(t *testing.T) {
	c := mocks.NewClient(t)
	c.EXPECT().Forget(mock.Anything, matching(&rememberv1.ForgetRequest{Id: 9})).Return(&rememberv1.ForgetResponse{Forgotten: 9}, nil).Once()

	require.NoError(t, client.NewMemory(c).Forget(t.Context(), 9))
}
