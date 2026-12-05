package recall_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	recallapi "github.com/hubloo/remember/internal/api/recall"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/recall"
	recallmocks "github.com/hubloo/remember/internal/recall/mocks"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// fixture is the API serving RecallService on the mock of the recalls.
type fixture struct {
	*apitest.Server
	recalls *recallmocks.Recalls
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{recalls: recallmocks.NewRecalls(t)}
	f.Server = apitest.New(t, recallapi.Module, fx.Provide(func() recall.Recalls { return f.recalls }))
	return f
}

func TestStartStartsTheRecallOfTheMessageForThePersonOfTheCaller(t *testing.T) {
	f := newFixture(t)
	want := recall.Message{
		Session: records.SessionKey{Agent: "claude-code", ID: "s-1"}, Turn: 3,
		Project:      project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"},
		Text:         "why do the tests fail",
		Previous:     "the build passes",
		SessionSoFar: []string{"run the build"},
	}
	f.recalls.EXPECT().Start(mock.Anything, int64(3), want).Return(nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/recalls", &rememberv1.StartRecallRequest{
		Agent: "claude-code", SessionId: "s-1", TurnIndex: 3,
		Project:         &rememberv1.ProjectRef{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"},
		Message:         "why do the tests fail",
		PreviousMessage: "the build passes",
		SessionSoFar:    []string{"run the build"},
	})

	apitest.Read(t, rec, &rememberv1.StartRecallResponse{})
}

func TestStartReadsTheLastMessagesOfTheSessionAlone(t *testing.T) {
	f := newFixture(t)
	var earlier []string
	for i := range recall.SessionSoFar + 3 {
		earlier = append(earlier, fmt.Sprintf("message %d", i+1))
	}
	f.recalls.EXPECT().Start(mock.Anything, int64(1), mock.MatchedBy(func(m recall.Message) bool {
		return assert.Equal(t, earlier[3:], m.SessionSoFar)
	})).Return(nil).Once()

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/recalls", &rememberv1.StartRecallRequest{
		Agent: "claude-code", SessionId: "s-1", TurnIndex: 9, Message: "and now", SessionSoFar: earlier,
	})

	apitest.Read(t, rec, &rememberv1.StartRecallResponse{})
}

func TestStartRefusesAMessageThatIsNotValid(t *testing.T) {
	f := newFixture(t)
	f.recalls.EXPECT().Start(mock.Anything, int64(3), mock.Anything).
		Return(fmt.Errorf("%w: the message is empty", recall.ErrInvalidRecall)).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/recalls", &rememberv1.StartRecallRequest{SessionId: "s-1", TurnIndex: 1})

	assert.Equal(t, "the message is empty", apitest.Failed(t, rec, api.InvalidArgument).GetMessage())
}

func TestGetAnswersTheItemsOfARecallReady(t *testing.T) {
	f := newFixture(t)
	written := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	f.recalls.EXPECT().Get(mock.Anything, int64(3), recall.Key{Session: "s-1", Turn: 3}).Return(recall.Result{
		State: recall.StateReady,
		Items: []recall.Item{{
			ID: 88123, Kind: store.KindFact, CreatedAt: written,
			FirstLine: "the tests run with make test", Takeaway: "run make test, not go test",
		}},
	}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/recalls/s-1/3", nil)

	answer := &rememberv1.GetRecallResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, rememberv1.RecallState_RECALL_STATE_READY, answer.GetState())
	require.Len(t, answer.GetItems(), 1)
	item := answer.GetItems()[0]
	assert.Equal(t, uint64(88123), item.GetId())
	assert.Equal(t, rememberv1.Kind_KIND_FACT, item.GetKind())
	assert.True(t, written.Equal(item.GetCreatedAt().AsTime()))
	assert.Equal(t, "the tests run with make test", item.GetFirstLine())
	assert.Equal(t, "run make test, not go test", item.GetTakeaway())
}

func TestGetAnswersWhereTheRecallStands(t *testing.T) {
	for state, want := range map[recall.State]rememberv1.RecallState{
		recall.StatePending: rememberv1.RecallState_RECALL_STATE_PENDING,
		recall.StateEmpty:   rememberv1.RecallState_RECALL_STATE_EMPTY,
		recall.StateFailed:  rememberv1.RecallState_RECALL_STATE_FAILED,
	} {
		f := newFixture(t)
		f.recalls.EXPECT().Get(mock.Anything, int64(1), recall.Key{Session: "s-1", Turn: 2}).
			Return(recall.Result{State: state}, nil).Once()

		rec := f.Do(apitest.Owner, http.MethodGet, "/v1/recalls/s-1/2", nil)

		answer := &rememberv1.GetRecallResponse{}
		apitest.Read(t, rec, answer)
		assert.Equal(t, want, answer.GetState(), state)
		assert.Empty(t, answer.GetItems(), state)
	}
}

func TestGetAnswersNotFoundForARecallTheServerDoesNotKeep(t *testing.T) {
	f := newFixture(t)
	f.recalls.EXPECT().Get(mock.Anything, int64(3), recall.Key{Session: "s-1", Turn: 3}).
		Return(recall.Result{State: recall.StateNotFound}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/recalls/s-1/3", nil)

	assert.Equal(t, "the server keeps no recall of this turn", apitest.Failed(t, rec, api.NotFound).GetMessage())
}

func TestGetFailsOnAStateTheSchemaDoesNotCarry(t *testing.T) {
	f := newFixture(t)
	f.recalls.EXPECT().Get(mock.Anything, int64(3), mock.Anything).Return(recall.Result{State: "selecting"}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/recalls/s-1/3", nil)

	apitest.Failed(t, rec, api.Internal)
	assert.Contains(t, f.Logs(), "selecting")
}

func TestGetFailsWhenTheRecallsFail(t *testing.T) {
	f := newFixture(t)
	f.recalls.EXPECT().Get(mock.Anything, int64(3), mock.Anything).Return(recall.Result{}, assert.AnError).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/recalls/s-1/3", nil)

	apitest.Failed(t, rec, api.Internal)
}
