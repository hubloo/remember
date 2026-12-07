package memory_test

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	"github.com/hubloo/remember/internal/api/memory"
	"github.com/hubloo/remember/internal/knowledge"
	knowledgemocks "github.com/hubloo/remember/internal/knowledge/mocks"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	recordsmocks "github.com/hubloo/remember/internal/records/mocks"
	"github.com/hubloo/remember/internal/search"
	searchmocks "github.com/hubloo/remember/internal/search/mocks"
	"github.com/hubloo/remember/internal/store"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

var (
	// golang is the project the session of the tests works in.
	golang = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	// golangRef is golang as the schema carries it.
	golangRef = &rememberv1.ProjectRef{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	// written is when the records of the tests were written.
	written = time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
)

// fixture is the API serving MemoryService on the mocks of the domains.
type fixture struct {
	*apitest.Server
	searcher  *searchmocks.Searcher
	records   *recordsmocks.Records
	knowledge *knowledgemocks.Knowledge
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		searcher: searchmocks.NewSearcher(t), records: recordsmocks.NewRecords(t), knowledge: knowledgemocks.NewKnowledge(t),
	}
	f.Server = apitest.New(t,
		memory.Module,
		fx.Provide(func() search.Searcher { return f.searcher }),
		fx.Provide(func() records.Records { return f.records }),
		fx.Provide(func() knowledge.Knowledge { return f.knowledge }),
	)
	return f
}

func TestSearchSearchesTheScopeForThePersonOfTheCaller(t *testing.T) {
	f := newFixture(t)
	want := search.Query{
		Texts: []string{"how do the tests run"}, Scope: search.ScopeCurrent, Project: golang, Limit: memory.SearchResults,
	}
	f.searcher.EXPECT().Search(mock.Anything, int64(3), want).Return(search.Results{Hits: []search.Hit{
		{Document: search.Document{
			ID: 88123, Kind: store.KindFact, Project: golang.Key, Organization: golang.Organization,
			Level: records.LevelProject, CreatedAt: written, FirstLine: "the tests run with make test",
		}, Score: 0.03},
		{Document: search.Document{
			ID: 91002, Kind: store.KindJournalEntry, Project: golang.Key, Organization: golang.Organization,
			CreatedAt: written, FirstLine: "ran the tests",
		}},
		{Document: search.Document{ID: 91003, Kind: store.KindSessionSummary, CreatedAt: written, FirstLine: "set up the laptop"}},
		{Document: search.Document{ID: 91004, Kind: store.KindFact, Level: records.LevelUser, FirstLine: "answers in English"}},
	}}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/search", &rememberv1.SearchRequest{Project: golangRef, Query: "how do the tests run"})

	answer := &rememberv1.SearchResponse{}
	apitest.Read(t, rec, answer)
	require.Len(t, answer.GetResults(), 4)
	fact := answer.GetResults()[0]
	assert.Equal(t, uint64(88123), fact.GetId())
	assert.Equal(t, rememberv1.Kind_KIND_FACT, fact.GetKind())
	assert.Equal(t, rememberv1.Level_LEVEL_PROJECT, fact.GetLevel())
	assert.Equal(t, golangRef.String(), fact.GetProject().String())
	assert.True(t, written.Equal(fact.GetCreatedAt().AsTime()))
	assert.Equal(t, "the tests run with make test", fact.GetLine())
	assert.Equal(t, rememberv1.Level_LEVEL_PROJECT, answer.GetResults()[1].GetLevel(), "an entry of a project")
	assert.Equal(t, rememberv1.Level_LEVEL_USER, answer.GetResults()[2].GetLevel(), "a summary outside any project")
	assert.Nil(t, answer.GetResults()[2].GetProject())
	assert.Equal(t, rememberv1.Level_LEVEL_USER, answer.GetResults()[3].GetLevel(), "a fact of the user")
	assert.Nil(t, answer.GetResults()[3].GetCreatedAt(), "no date is no time")
	assert.Empty(t, answer.GetKnownProjects())
	assert.False(t, answer.GetUnknownProject())
}

func TestSearchReadsTheScopeOfTheRequestCurrentForOneItDoesNotKnow(t *testing.T) {
	for scope, want := range map[rememberv1.SearchScope]search.Scope{
		rememberv1.SearchScope_SEARCH_SCOPE_UNSPECIFIED: search.ScopeCurrent,
		rememberv1.SearchScope_SEARCH_SCOPE_CURRENT:     search.ScopeCurrent,
		rememberv1.SearchScope_SEARCH_SCOPE_ALL:         search.ScopeAll,
		rememberv1.SearchScope(9):                       search.ScopeCurrent,
	} {
		f := newFixture(t)
		f.searcher.EXPECT().Search(mock.Anything, int64(1), mock.MatchedBy(func(q search.Query) bool {
			return q.Scope == want
		})).Return(search.Results{}, nil).Once()

		body, err := proto.Marshal(&rememberv1.SearchRequest{Query: "tests", Scope: scope})
		require.NoError(t, err)
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/search", bytes.NewReader(body))
		r.Header.Set("Content-Type", api.ContentTypeProtobuf)

		apitest.Read(t, f.Serve(apitest.Owner, r), &rememberv1.SearchResponse{})
	}
}

func TestSearchAnswersTheProjectsOfThePersonForANameOfNone(t *testing.T) {
	f := newFixture(t)
	f.searcher.EXPECT().Search(mock.Anything, int64(3), mock.MatchedBy(func(q search.Query) bool {
		return q.Scope == search.ScopeNamed && q.Named == "rust"
	})).Return(search.Results{Unknown: true, KnownProjects: []project.Project{golang, {Key: "folder:notes"}}}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/search", &rememberv1.SearchRequest{
		Query: "tests", Scope: rememberv1.SearchScope_SEARCH_SCOPE_NAMED, ProjectName: "rust",
	})

	answer := &rememberv1.SearchResponse{}
	apitest.Read(t, rec, answer)
	assert.True(t, answer.GetUnknownProject())
	assert.Empty(t, answer.GetResults())
	require.Len(t, answer.GetKnownProjects(), 2)
	assert.Equal(t, golangRef.String(), answer.GetKnownProjects()[0].String())
	assert.Equal(t, "notes", answer.GetKnownProjects()[1].GetName())
}

func TestSearchTellsANameUnknownToAPersonWithoutProjects(t *testing.T) {
	f := newFixture(t)
	f.searcher.EXPECT().Search(mock.Anything, int64(3), mock.Anything).Return(search.Results{Unknown: true}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/search", &rememberv1.SearchRequest{
		Query: "tests", Scope: rememberv1.SearchScope_SEARCH_SCOPE_NAMED, ProjectName: "rust",
	})

	answer := &rememberv1.SearchResponse{}
	apitest.Read(t, rec, answer)
	assert.True(t, answer.GetUnknownProject())
	assert.Empty(t, answer.GetResults())
	assert.Empty(t, answer.GetKnownProjects())
}

func TestSearchRefusesAnEmptyQuery(t *testing.T) {
	f := newFixture(t)
	f.searcher.EXPECT().Search(mock.Anything, int64(3), mock.MatchedBy(func(q search.Query) bool {
		return len(q.Texts) == 0
	})).Return(search.Results{}, search.ErrEmptyQuery).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/search", &rememberv1.SearchRequest{Query: "  "})

	assert.Equal(t, "the query is empty", apitest.Failed(t, rec, api.InvalidArgument).GetMessage())
}

func TestSearchFailsWhenTheSearcherFails(t *testing.T) {
	f := newFixture(t)
	f.searcher.EXPECT().Search(mock.Anything, int64(3), mock.Anything).Return(search.Results{}, assert.AnError).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/search", &rememberv1.SearchRequest{Query: "tests"})

	apitest.Failed(t, rec, api.Internal)
}

func TestGetReadsTheRecordsOfTheIdsInFull(t *testing.T) {
	f := newFixture(t)
	f.records.EXPECT().Get(mock.Anything, int64(3), []int64{88123, 91002, 77, 88123, 77}).Return(records.Found{
		Records: []records.Record{
			{
				ID: 88123, Kind: store.KindFact, Level: records.LevelProject, Project: golang, CreatedAt: written,
				Text: "the tests run with make test", State: records.StateReplaced, ReplacedBy: 99000,
			},
			{ID: 91002, Kind: store.KindThread, Level: records.LevelUser, CreatedAt: written, Text: "move the notes"},
		},
		NotFound: []int64{77},
	}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/get", &rememberv1.GetRequest{
		Ids: []uint64{88123, 91002, 77, math.MaxUint64, 88123, 77, math.MaxUint64},
	})

	answer := &rememberv1.GetResponse{}
	apitest.Read(t, rec, answer)
	require.Len(t, answer.GetRecords(), 2)
	fact := answer.GetRecords()[0]
	assert.Equal(t, uint64(88123), fact.GetId())
	assert.Equal(t, rememberv1.Kind_KIND_FACT, fact.GetKind())
	assert.Equal(t, rememberv1.Level_LEVEL_PROJECT, fact.GetLevel())
	assert.Equal(t, golangRef.String(), fact.GetProject().String())
	assert.True(t, written.Equal(fact.GetCreatedAt().AsTime()))
	assert.Equal(t, "the tests run with make test", fact.GetText())
	assert.Equal(t, rememberv1.FactState_FACT_STATE_REPLACED, fact.GetState())
	assert.Equal(t, uint64(99000), fact.GetReplacedBy())
	thread := answer.GetRecords()[1]
	assert.Equal(t, rememberv1.FactState_FACT_STATE_UNSPECIFIED, thread.GetState())
	assert.Nil(t, thread.GetProject())
	assert.Equal(t, []uint64{77, math.MaxUint64}, answer.GetNotFound(), "each once, an id over those the server gives among them")
}

func TestGetRefusesMoreIdsThanItReads(t *testing.T) {
	f := newFixture(t)
	ids := make([]uint64, records.GetLimit+1)
	for i := range ids {
		ids[i] = uint64(i + 1)
	}

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/get", &rememberv1.GetRequest{Ids: ids})

	got := apitest.Failed(t, rec, api.PayloadTooLarge)
	assert.Equal(t, "a get reads 50 ids at most, not 51", got.GetMessage())
}

func TestGetAnswersTheLimitOfTheRecords(t *testing.T) {
	f := newFixture(t)
	f.records.EXPECT().Get(mock.Anything, int64(3), mock.Anything).
		Return(records.Found{}, fmt.Errorf("%w: a get reads 50 ids at most, not 51", records.ErrTooMany)).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/get", &rememberv1.GetRequest{Ids: []uint64{1}})

	assert.Equal(t, "a get reads 50 ids at most, not 51", apitest.Failed(t, rec, api.PayloadTooLarge).GetMessage())
}

func TestGetFailsWhenTheRecordsFail(t *testing.T) {
	f := newFixture(t)
	f.records.EXPECT().Get(mock.Anything, int64(3), mock.Anything).Return(records.Found{}, assert.AnError).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/get", &rememberv1.GetRequest{Ids: []uint64{1}})

	apitest.Failed(t, rec, api.Internal)
}

func TestRememberKeepsTheFactForThePersonOfTheCaller(t *testing.T) {
	f := newFixture(t)
	want := knowledge.Statement{Project: golang, Statement: "the tests run with make test", Why: "go test misses the tags", Replaces: 88123}
	f.knowledge.EXPECT().Remember(mock.Anything, int64(3), want).
		Return(knowledge.Remembered{Outcome: knowledge.OutcomeReplaced, ID: 99000, Replaced: 88123}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/remember", &rememberv1.RememberRequest{
		Project: golangRef, Statement: "the tests run with make test", Why: "go test misses the tags", Replaces: 88123,
	})

	answer := &rememberv1.RememberResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, rememberv1.RememberOutcome_REMEMBER_OUTCOME_REPLACED, answer.GetOutcome())
	assert.Equal(t, uint64(99000), answer.GetId())
	assert.Equal(t, uint64(88123), answer.GetReplacedId())
}

func TestRememberAnswersWhatBecameOfTheFact(t *testing.T) {
	for outcome, want := range map[knowledge.Outcome]rememberv1.RememberOutcome{
		knowledge.OutcomeNew:   rememberv1.RememberOutcome_REMEMBER_OUTCOME_NEW,
		knowledge.OutcomeKnown: rememberv1.RememberOutcome_REMEMBER_OUTCOME_KNOWN,
	} {
		f := newFixture(t)
		f.knowledge.EXPECT().Remember(mock.Anything, int64(1), knowledge.Statement{Statement: "answer in English"}).
			Return(knowledge.Remembered{Outcome: outcome, ID: 99000}, nil).Once()

		rec := f.Do(apitest.Owner, http.MethodPost, "/v1/remember", &rememberv1.RememberRequest{Statement: "answer in English"})

		answer := &rememberv1.RememberResponse{}
		apitest.Read(t, rec, answer)
		assert.Equal(t, want, answer.GetOutcome(), outcome)
		assert.Zero(t, answer.GetReplacedId(), outcome)
	}
}

func TestRememberAnswersTheCodesOfTheKnowledge(t *testing.T) {
	for err, want := range map[error]api.Code{
		knowledge.ErrEmptyStatement: api.InvalidArgument,
		knowledge.ErrFactNotFound:   api.NotFound,
		knowledge.ErrFactReplaced:   api.InvalidArgument,
		assert.AnError:              api.Internal,
	} {
		f := newFixture(t)
		f.knowledge.EXPECT().Remember(mock.Anything, int64(3), mock.Anything).Return(knowledge.Remembered{}, err).Once()

		rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/remember", &rememberv1.RememberRequest{Replaces: 12})

		apitest.Failed(t, rec, want)
	}
}

func TestRememberNamesTheKindOfTheRecordAReplacesNamesWhenItIsNoFact(t *testing.T) {
	f := newFixture(t)
	notAFact := &knowledge.NotAFactError{ID: 46, Kind: store.KindThread}
	f.knowledge.EXPECT().Remember(mock.Anything, int64(3), mock.Anything).
		Return(knowledge.Remembered{}, fmt.Errorf("remember a fact: %w", notAFact)).Once()
	f.knowledge.EXPECT().Remember(mock.Anything, int64(3), mock.Anything).
		Return(knowledge.Remembered{}, fmt.Errorf("remember a fact: the fact 47: %w", knowledge.ErrFactNotFound)).Once()

	thread := apitest.Failed(t, f.Do(apitest.Laptop, http.MethodPost, "/v1/remember", &rememberv1.RememberRequest{Replaces: 46}), api.NotFound)
	nothing := apitest.Failed(t, f.Do(apitest.Laptop, http.MethodPost, "/v1/remember", &rememberv1.RememberRequest{Replaces: 47}), api.NotFound)

	assert.Equal(t, rememberv1.Kind_KIND_THREAD, thread.GetKind())
	assert.Equal(t, "the memory holds no fact of this id", thread.GetMessage())
	assert.Equal(t, rememberv1.Kind_KIND_UNSPECIFIED, nothing.GetKind())
}

func TestRememberAnswersNotFoundForAnIdOverThoseTheServerGives(t *testing.T) {
	f := newFixture(t)

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/remember", &rememberv1.RememberRequest{Statement: "s", Replaces: math.MaxUint64})

	assert.Equal(t, "the memory holds no fact of this id", apitest.Failed(t, rec, api.NotFound).GetMessage())
}

func TestRememberFailsOnAnOutcomeTheSchemaDoesNotCarry(t *testing.T) {
	f := newFixture(t)
	f.knowledge.EXPECT().Remember(mock.Anything, int64(3), mock.Anything).
		Return(knowledge.Remembered{Outcome: "merged"}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/remember", &rememberv1.RememberRequest{Statement: "s"})

	apitest.Failed(t, rec, api.Internal)
}

func TestForgetForgetsTheRecordForThePersonOfTheCaller(t *testing.T) {
	f := newFixture(t)
	f.knowledge.EXPECT().Forget(mock.Anything, int64(3), int64(88123)).
		Return(knowledge.Forgotten{ID: 88123, Rewritten: []int64{91002, 91003}}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/forget", &rememberv1.ForgetRequest{Id: 88123})

	answer := &rememberv1.ForgetResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, uint64(88123), answer.GetForgotten())
	assert.Equal(t, []uint64{91002, 91003}, answer.GetRewritten())
}

func TestForgetAnswersNotFoundForARecordThePersonDoesNotHold(t *testing.T) {
	f := newFixture(t)
	f.knowledge.EXPECT().Forget(mock.Anything, int64(3), int64(88123)).
		Return(knowledge.Forgotten{}, fmt.Errorf("forget a record: %w", records.ErrNotFound)).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/forget", &rememberv1.ForgetRequest{Id: 88123})

	assert.Equal(t, "the memory holds no record of this id", apitest.Failed(t, rec, api.NotFound).GetMessage())
}

func TestForgetAnswersNotFoundForAnIdOverThoseTheServerGives(t *testing.T) {
	f := newFixture(t)

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/forget", &rememberv1.ForgetRequest{Id: math.MaxUint64})

	apitest.Failed(t, rec, api.NotFound)
}

func TestForgetFailsWhenTheKnowledgeFails(t *testing.T) {
	f := newFixture(t)
	f.knowledge.EXPECT().Forget(mock.Anything, int64(3), int64(88123)).Return(knowledge.Forgotten{}, assert.AnError).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/forget", &rememberv1.ForgetRequest{Id: 88123})

	apitest.Failed(t, rec, api.Internal)
}
