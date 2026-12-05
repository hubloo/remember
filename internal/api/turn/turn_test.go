package turn_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	"github.com/hubloo/remember/internal/api/turn"
	"github.com/hubloo/remember/internal/journal"
	journalmocks "github.com/hubloo/remember/internal/journal/mocks"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	sessionmocks "github.com/hubloo/remember/internal/session/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// started is when the user sent the message of the turns of the tests.
var started = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

// fixture is the API serving TurnService on the mocks of the journal and of the sessions.
type fixture struct {
	*apitest.Server
	journal *journalmocks.Journal
	ender   *sessionmocks.Ender
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{journal: journalmocks.NewJournal(t), ender: sessionmocks.NewEnder(t)}
	f.Server = apitest.New(t,
		turn.Module,
		fx.Provide(func() journal.Journal { return f.journal }),
		fx.Provide(func() session.Ender { return f.ender }),
	)
	return f
}

// trace returns the turn index of the session "s-1", as a machine sends it.
func trace(index uint32) *rememberv1.TurnTrace {
	return &rememberv1.TurnTrace{
		Agent: journal.ClaudeCode, SessionId: "s-1", TurnIndex: index,
		StartedAt:   timestamppb.New(started),
		EndedAt:     timestamppb.New(started.Add(time.Minute)),
		UserMessage: fmt.Sprintf("message %d", index),
	}
}

// key is the key of the turn index of the session "s-1".
func key(index uint32) *rememberv1.TurnKey {
	return &rememberv1.TurnKey{SessionId: "s-1", TurnIndex: index}
}

// submit sends turns as id.
func (f *fixture) submit(t *testing.T, turns ...*rememberv1.TurnTrace) *rememberv1.SubmitTurnsResponse {
	t.Helper()
	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/turns", &rememberv1.SubmitTurnsRequest{Turns: turns})
	answer := &rememberv1.SubmitTurnsResponse{}
	apitest.Read(t, rec, answer)
	return answer
}

// keys returns the keys of turns.
func keys(turns []*rememberv1.TurnKey) []string {
	out := make([]string, len(turns))
	for i, k := range turns {
		out[i] = fmt.Sprintf("%s/%d", k.GetSessionId(), k.GetTurnIndex())
	}
	return out
}

// refused returns the keys of the turns refused, each with its code.
func refused(turns []*rememberv1.RefusedTurn) map[string]string {
	out := map[string]string{}
	for _, r := range turns {
		out[keys([]*rememberv1.TurnKey{r.GetTurn()})[0]] = r.GetCode()
	}
	return out
}

func TestSubmitKeepsEachTurnForTheMachineOfTheCaller(t *testing.T) {
	f := newFixture(t)
	sent := &rememberv1.TurnTrace{
		Agent: "claude-code", SessionId: "s-1", TurnIndex: 4,
		Project:         &rememberv1.ProjectRef{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"},
		StartedAt:       timestamppb.New(started),
		EndedAt:         timestamppb.New(started.Add(time.Minute)),
		UserMessage:     "run the tests",
		PreviousMessage: "the build passes",
		Actions: []*rememberv1.Action{
			{Tool: "Bash", Input: "go test ./...", Output: "ok"},
			{Tool: "Edit", Input: "main.go", Output: "denied", Failed: true},
		},
		Answer:       "the tests pass",
		FilesTouched: []string{"main.go"},
	}
	want := journal.Trace{
		Session: records.SessionKey{Agent: "claude-code", ID: "s-1"}, Turn: 4,
		Project:   project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"},
		StartedAt: started, EndedAt: started.Add(time.Minute),
		UserMessage: "run the tests", PreviousMessage: "the build passes",
		Actions: []journal.Action{
			{Tool: "Bash", Input: "go test ./...", Output: "ok"},
			{Tool: "Edit", Input: "main.go", Output: "denied", Failed: true},
		},
		Answer: "the tests pass", FilesTouched: []string{"main.go"},
	}
	f.journal.EXPECT().Store(mock.Anything, int64(3), int64(7), want).Return(nil).Once()

	answer := f.submit(t, sent)

	assert.Equal(t, []string{"s-1/4"}, keys(answer.GetAccepted()))
	assert.Empty(t, answer.GetRefused())
}

func TestSubmitOverTheSocketKeepsTheTurnsOfTheOwner(t *testing.T) {
	f := newFixture(t)
	f.journal.EXPECT().Store(mock.Anything, int64(1), int64(1), mock.Anything).Return(nil).Once()

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/turns", &rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{trace(1)}})

	answer := &rememberv1.SubmitTurnsResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, []string{"s-1/1"}, keys(answer.GetAccepted()))
}

func TestSubmitAnswersEachTurnApart(t *testing.T) {
	f := newFixture(t)
	f.journal.EXPECT().Store(mock.Anything, int64(3), int64(7), mock.Anything).RunAndReturn(
		func(_ context.Context, _, _ int64, tr journal.Trace) error {
			switch tr.Turn {
			case 2:
				return fmt.Errorf("%w: \"codex\"", journal.ErrUnknownAgent)
			case 3:
				return fmt.Errorf("%w: the trace has no end", journal.ErrInvalidTrace)
			}
			return nil
		}).Times(4)

	answer := f.submit(t, trace(1), trace(2), trace(3), trace(4))

	assert.Equal(t, []string{"s-1/1", "s-1/4"}, keys(answer.GetAccepted()), "a turn never fails the others")
	assert.Equal(t, map[string]string{"s-1/3": "INVALID_ARGUMENT"}, refused(answer.GetRefused()),
		"a turn of an agent a newer server may take is in neither list")
}

func TestSubmitRefusesATurnOverItsLimitAlone(t *testing.T) {
	f := newFixture(t)
	large := trace(2)
	large.UserMessage = strings.Repeat("a", turn.MaxTurn)
	f.journal.EXPECT().Store(mock.Anything, int64(3), int64(7), mock.Anything).Return(nil).Twice()

	answer := f.submit(t, trace(1), large, trace(3))

	assert.Equal(t, []string{"s-1/1", "s-1/3"}, keys(answer.GetAccepted()))
	assert.Equal(t, map[string]string{"s-1/2": "PAYLOAD_TOO_LARGE"}, refused(answer.GetRefused()))
}

func TestSubmitReadsTheFirstTurnsOfALongerBatch(t *testing.T) {
	f := newFixture(t)
	batch := make([]*rememberv1.TurnTrace, turn.MaxTurns+2)
	for i := range batch {
		batch[i] = trace(uint32(i + 1))
	}
	f.journal.EXPECT().Store(mock.Anything, int64(3), int64(7), mock.Anything).Return(nil).Times(turn.MaxTurns)

	answer := f.submit(t, batch...)

	require.Len(t, answer.GetAccepted(), turn.MaxTurns)
	assert.Equal(t, key(turn.MaxTurns).String(), answer.GetAccepted()[turn.MaxTurns-1].String())
	assert.Empty(t, answer.GetRefused(), "the turns past the first are sent again with the next batch")
}

func TestSubmitRefusesATurnWhoseTimeDoesNotRead(t *testing.T) {
	f := newFixture(t)
	f.journal.EXPECT().Store(mock.Anything, int64(3), int64(7), mock.Anything).Return(nil).Once()
	bad := trace(2)
	bad.EndedAt = &timestamppb.Timestamp{Seconds: math.MaxInt64}
	body, err := proto.Marshal(&rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{trace(1), bad}})
	require.NoError(t, err)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/turns", bytes.NewReader(body))
	r.Header.Set("Content-Type", api.ContentTypeProtobuf)

	rec := f.Serve(apitest.Laptop, r)

	answer := &rememberv1.SubmitTurnsResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, []string{"s-1/1"}, keys(answer.GetAccepted()))
	assert.Equal(t, map[string]string{"s-1/2": "INVALID_ARGUMENT"}, refused(answer.GetRefused()))
}

func TestSubmitStopsTheBatchAtATurnTheJournalFailedToKeep(t *testing.T) {
	f := newFixture(t)
	f.journal.EXPECT().Store(mock.Anything, int64(3), int64(7), mock.Anything).RunAndReturn(
		func(_ context.Context, _, _ int64, tr journal.Trace) error {
			if tr.Turn == 2 {
				return errors.New("database is locked")
			}
			return nil
		}).Twice()
	large := trace(3)
	large.UserMessage = strings.Repeat("a", turn.MaxTurn)

	answer := f.submit(t, trace(1), trace(2), large, trace(4))

	assert.Equal(t, []string{"s-1/1"}, keys(answer.GetAccepted()))
	assert.Empty(t, answer.GetRefused(), "the turns after it wait for the next batch, whatever they are")
	assert.Equal(t, 1, strings.Count(f.Logs(), "database is locked"), "logged once for the batch")
	assert.NotContains(t, f.Logs(), "message 2", "what the turn holds is never logged")
}

func TestSubmitStopsWhenTheCallerLeaves(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	f.journal.EXPECT().Store(mock.Anything, int64(3), int64(7), mock.Anything).RunAndReturn(
		func(context.Context, int64, int64, journal.Trace) error {
			cancel()
			return context.Canceled
		}).Once()
	body, err := proto.Marshal(&rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{trace(1), trace(2)}})
	require.NoError(t, err)
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/turns", bytes.NewReader(body))
	r.Header.Set("Content-Type", api.ContentTypeProtobuf)

	rec := f.Serve(apitest.Laptop, r)

	assert.Equal(t, 499, rec.Code)
}

func TestSubmitRefusesARequestOverItsLimit(t *testing.T) {
	f := newFixture(t)
	turns := make([]*rememberv1.TurnTrace, 5)
	for i := range turns {
		turns[i] = trace(uint32(i + 1))
		turns[i].Answer = strings.Repeat("a", turn.MaxTurn-1024)
	}

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/turns", &rememberv1.SubmitTurnsRequest{Turns: turns})

	apitest.Failed(t, rec, api.PayloadTooLarge)
}

func TestEndAsksTheEndOfTheSessionOfThePath(t *testing.T) {
	f := newFixture(t)
	want := session.End{Session: records.SessionKey{Agent: "claude-code", ID: "s-1"}, TurnCount: 12}
	f.ender.EXPECT().AskEnd(mock.Anything, int64(3), want).Return(nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/sessions/s-1/end", &rememberv1.EndSessionRequest{
		SessionId: "another", Agent: "claude-code", TurnCount: 12,
		Reason: rememberv1.SessionEndReason_SESSION_END_REASON_EXITED,
	})

	apitest.Read(t, rec, &rememberv1.EndSessionResponse{})
}

func TestEndRefusesAnEndThatIsNotValid(t *testing.T) {
	f := newFixture(t)
	f.ender.EXPECT().AskEnd(mock.Anything, int64(3), mock.Anything).
		Return(fmt.Errorf("%w: the turn count 0 is below 1", session.ErrInvalidEnd)).Once()

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/sessions/s-1/end", &rememberv1.EndSessionRequest{Agent: "claude-code"})

	got := apitest.Failed(t, rec, api.InvalidArgument)
	assert.Equal(t, "the turn count 0 is below 1", got.GetMessage())
}
