package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/modeltest"
)

// registry is a model.Registry of the models it holds.
type registry map[model.Role]model.Model

func (r registry) Model(role model.Role) (model.Model, error) {
	m, ok := r[role]
	if !ok {
		return nil, fmt.Errorf("%w: %q", model.ErrUnknownRole, role)
	}
	return m, nil
}

// held is a model whose calls run until the test ends them.
type held struct {
	calls chan *heldCall
}

// heldCall is a call of a held model, which ends once done is closed.
type heldCall struct {
	done chan struct{}
}

func newHeld() *held {
	return &held{calls: make(chan *heldCall, 100)}
}

func (h *held) Complete(ctx context.Context, _ model.Request) (model.Response, error) {
	c := &heldCall{done: make(chan struct{})}
	h.calls <- c
	select {
	case <-c.done:
		return model.Response{Text: "done"}, nil
	case <-ctx.Done():
		return model.Response{}, ctx.Err()
	}
}

// running returns the next call the model received.
func (h *held) running(t *testing.T) *heldCall {
	t.Helper()
	select {
	case c := <-h.calls:
		return c
	case <-time.After(bound):
		require.FailNow(t, "the model received no call")
		return nil
	}
}

// signals collects what a limiter tells the tests, and what the calls of the test did.
type signals[T any] chan T

func (s signals[T]) next(t *testing.T) T {
	t.Helper()
	select {
	case v := <-s:
		return v
	case <-time.After(bound):
		require.FailNow(t, "nothing happened")
		var zero T
		return zero
	}
}

var ping = model.Request{Prompt: "ping"}

func TestALimiterLetsAsManyCallsRunAtOnceAsItHasPlaces(t *testing.T) {
	waited := make(signals[jobs.Priority], 10)
	l := jobs.NewLimiter(2, func(p jobs.Priority) { waited <- p })
	require.NoError(t, l.Acquire(t.Context()))
	require.NoError(t, l.Acquire(t.Context()))
	acquired := make(signals[error], 1)

	go func() { acquired <- l.Acquire(t.Context()) }()

	assert.Equal(t, jobs.PriorityRest, waited.next(t))
	assert.Empty(t, acquired)
	l.Release()
	require.NoError(t, acquired.next(t))
}

func TestALimiterServesTheGreatestPriorityFirstThenTheFirstCome(t *testing.T) {
	waited := make(signals[jobs.Priority], 10)
	l := jobs.NewLimiter(1, func(p jobs.Priority) { waited <- p })
	require.NoError(t, l.Acquire(t.Context()))
	served := make(signals[string], 10)
	for _, call := range []struct {
		name     string
		priority jobs.Priority
	}{
		{"rest", jobs.PriorityRest},
		{"journal-1", jobs.PriorityJournal},
		{"recall", jobs.PriorityRecall},
		{"journal-2", jobs.PriorityJournal},
		{"remember", jobs.PriorityRemember},
		{"end", jobs.PrioritySessionEnd},
	} {
		go func() {
			if l.Acquire(jobs.WithPriority(t.Context(), call.priority)) == nil {
				served <- call.name
			}
		}()
		require.Equal(t, call.priority, waited.next(t))
	}

	var order []string
	for range 6 {
		l.Release()
		order = append(order, served.next(t))
	}

	assert.Equal(t, []string{"recall", "remember", "journal-1", "journal-2", "end", "rest"}, order)
}

func TestACallWhoseContextEndsLeavesTheQueue(t *testing.T) {
	waited := make(signals[jobs.Priority], 10)
	l := jobs.NewLimiter(1, func(p jobs.Priority) { waited <- p })
	require.NoError(t, l.Acquire(t.Context()))
	ctx, cancel := context.WithCancel(jobs.WithPriority(t.Context(), jobs.PriorityRecall))
	given, other := make(signals[error], 1), make(signals[error], 1)
	go func() { given <- l.Acquire(ctx) }()
	waited.next(t)
	go func() { other <- l.Acquire(t.Context()) }()
	waited.next(t)

	cancel()

	require.ErrorIs(t, given.next(t), context.Canceled)
	l.Release()
	require.NoError(t, other.next(t), "the place goes to the call that still waits")
	l.Release()
	require.NoError(t, l.Acquire(t.Context()), "no place was lost")
}

func TestACallWhoseContextEndedTakesNoPlace(t *testing.T) {
	l := jobs.NewLimiter(1, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.ErrorIs(t, l.Acquire(ctx), context.Canceled)
	require.NoError(t, l.Acquire(t.Context()))
}

func TestBoundRunsAtMostTheLimitOfEachRoleAtOnce(t *testing.T) {
	fast, strong := newHeld(), newHeld()
	waited := make(signals[model.Role], 10)
	r := jobs.BoundWatched(registry{model.Fast: fast, model.Strong: strong}, jobs.Limits{Fast: 1, Strong: 2},
		func(role model.Role, _ jobs.Priority) { waited <- role })
	strongModel, err := r.Model(model.Strong)
	require.NoError(t, err)
	fastModel, err := r.Model(model.Fast)
	require.NoError(t, err)
	ended := make(signals[error], 10)
	complete := func(m model.Model) {
		go func() {
			_, err := m.Complete(t.Context(), ping)
			ended <- err
		}()
	}

	complete(strongModel)
	complete(strongModel)
	first, second := strong.running(t), strong.running(t)
	complete(strongModel)
	assert.Equal(t, model.Strong, waited.next(t), "the third call of the strong model waits")
	complete(fastModel)
	fastCall := fast.running(t)
	close(first.done)
	require.NoError(t, ended.next(t))
	third := strong.running(t)

	for _, c := range []*heldCall{second, third, fastCall} {
		close(c.done)
		require.NoError(t, ended.next(t))
	}
	assert.Empty(t, waited)
}

func TestBoundTakesTheDefaultLimitForALimitBelowOne(t *testing.T) {
	strong := newHeld()
	waited := make(signals[model.Role], 10)
	r := jobs.BoundWatched(registry{model.Strong: strong}, jobs.Limits{Strong: -1},
		func(role model.Role, _ jobs.Priority) { waited <- role })
	m, err := r.Model(model.Strong)
	require.NoError(t, err)
	ended := make(signals[error], 10)

	for range jobs.DefaultLimits.Strong + 1 {
		go func() {
			_, err := m.Complete(t.Context(), ping)
			ended <- err
		}()
	}

	waited.next(t)
	for range jobs.DefaultLimits.Strong + 1 {
		close(strong.running(t).done)
		require.NoError(t, ended.next(t))
	}
}

func TestBoundRefusesARequestItCannotSendWithoutWaitingForAPlace(t *testing.T) {
	strong := newHeld()
	m, err := jobs.Bound(registry{model.Strong: strong}, jobs.Limits{Strong: 1}).Model(model.Strong)
	require.NoError(t, err)
	ended := make(signals[error], 1)
	go func() {
		_, err := m.Complete(t.Context(), ping)
		ended <- err
	}()
	call := strong.running(t)

	_, err = m.Complete(t.Context(), model.Request{Prompt: " "})

	require.ErrorIs(t, err, model.ErrInvalidRequest)
	close(call.done)
	require.NoError(t, ended.next(t))
}

func TestBoundGivesTheErrorsOfTheRegistryAndTheModelsOfOtherRoles(t *testing.T) {
	other := newHeld()
	r := jobs.Bound(registry{"other": other}, jobs.DefaultLimits)

	_, err := r.Model(model.Strong)
	require.ErrorIs(t, err, model.ErrUnknownRole)
	m, err := r.Model("other")
	require.NoError(t, err)
	assert.Same(t, other, m, "only the roles of the server are bounded")
}

func TestBoundModelsPassTheContract(t *testing.T) {
	modeltest.Run(t, func(*testing.T) modeltest.Subject {
		s := &scripted{}
		m, err := jobs.Bound(registry{model.Strong: s}, jobs.DefaultLimits).Model(model.Strong)
		require.NoError(t, err)
		return modeltest.Subject{
			Model: m,
			Answer: func(text string, usage model.Usage) {
				s.script(func(context.Context) (model.Response, error) {
					return model.Response{Text: text, Usage: usage}, nil
				})
			},
			Refuse:   func() { s.fail(model.ErrRefused) },
			Truncate: func() { s.fail(model.ErrTruncated) },
			Reject:   func() { s.fail(model.ErrUnavailable) },
			Fail:     func() { s.fail(model.ErrFailed) },
			Hang: func() {
				s.script(func(ctx context.Context) (model.Response, error) {
					<-ctx.Done()
					return model.Response{}, ctx.Err()
				})
			},
			Received: s.received,
		}
	})
}

func TestBoundModelsReachEveryModule(t *testing.T) {
	strong := newHeld()
	var got model.Registry
	app := fxtest.New(t,
		fx.Supply(fx.Annotate(registry{model.Strong: strong}, fx.As(new(model.Registry)))),
		jobs.BoundModels,
		fx.Module("journal", fx.Populate(&got)),
	)
	app.RequireStart().RequireStop()

	m, err := got.Model(model.Strong)

	require.NoError(t, err)
	assert.NotSame(t, strong, m, "the module receives the bounded model")
}

// scripted is a model as a provider would run it, whose answer the test scripts.
type scripted struct {
	mu     sync.Mutex
	answer func(ctx context.Context) (model.Response, error)
	last   *modeltest.Received
}

func (s *scripted) script(answer func(ctx context.Context) (model.Response, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = answer
}

func (s *scripted) fail(err error) {
	s.script(func(context.Context) (model.Response, error) { return model.Response{}, err })
}

func (s *scripted) received() (modeltest.Received, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return modeltest.Received{}, false
	}
	return *s.last, true
}

func (s *scripted) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	if err := req.Validate(); err != nil {
		return model.Response{}, err
	}
	call, cancel := context.WithTimeout(ctx, req.CallTimeout())
	defer cancel()
	s.mu.Lock()
	s.last = &modeltest.Received{System: req.System, Prompt: req.Prompt, MaxOutputTokens: req.MaxOutputTokens, Schema: req.Schema}
	answer := s.answer
	s.mu.Unlock()
	resp, err := answer(call)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return model.Response{}, model.ErrTimeout
	}
	return resp, err
}
