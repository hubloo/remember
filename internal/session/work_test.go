package session_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/journal"
	journalmocks "github.com/hubloo/remember/internal/journal/mocks"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/session/mocks"
	"github.com/hubloo/remember/internal/store"
)

// work is the work of the ends on mocks, at the time now.
func work(t *testing.T) (jobs.Work, *mocks.Sessions, *journalmocks.Traces, *mocks.Ender) {
	t.Helper()
	sessions, traces, ender := mocks.NewSessions(t), journalmocks.NewTraces(t), mocks.NewEnder(t)
	w := session.NewEndWorkAt(session.WorkParams{
		Store:    units{},
		Sessions: func(store.Tx) session.Sessions { return sessions },
		Traces:   func(store.Tx) journal.Traces { return traces },
		Ender:    ender,
	}, func() time.Time { return now })
	return w, sessions, traces, ender
}

// sessionOf returns the session of the job id of ada, named after it.
func sessionOf(id int64) session.Session {
	return session.Session{ID: id, Key: records.SessionKey{Agent: "claude-code", ID: fmt.Sprint("s", id)}}
}

// pending has the session of each job of ada hold the traces pending gives it, none by default.
func pending(sessions *mocks.Sessions, traces *journalmocks.Traces, jobs []records.Job, held map[int64]int) {
	for _, j := range jobs {
		s := sessionOf(j.ID)
		sessions.EXPECT().Get(mock.Anything, ada, j.ID).Return(s, nil).Once()
		traces.EXPECT().Pending(mock.Anything, ada, s.Key).Return(held[j.ID], nil).Once()
	}
}

func jobsOf(ids ...int64) []records.Job {
	all := make([]records.Job, len(ids))
	for i, id := range ids {
		all[i] = records.Job{Person: ada, ID: id}
	}
	return all
}

func TestTheWorkOfTheEndsIsNamedAfterThem(t *testing.T) {
	w, _, _, _ := work(t)

	assert.Equal(t, "session.end", w.Name())
}

func TestTheWorkGivesTheEndsDueWhoseSessionHasNoTracePending(t *testing.T) {
	w, sessions, traces, _ := work(t)
	sessions.EXPECT().Due(mock.Anything, now, 3).Return(jobsOf(5, 6, 7), nil)
	pending(sessions, traces, jobsOf(5, 6, 7), map[int64]int{6: 1})
	sessions.EXPECT().Due(mock.Anything, now, 6).Return(jobsOf(5, 6, 7, 8), nil)
	pending(sessions, traces, jobsOf(8), nil)

	keys, err := w.Due(t.Context(), 3)

	require.NoError(t, err)
	assert.Equal(t, []string{"3/5", "3/7", "3/8"}, keys)
}

func TestTheWorkGivesNoMoreEndsThanAsked(t *testing.T) {
	w, sessions, traces, _ := work(t)
	sessions.EXPECT().Due(mock.Anything, now, 2).Return(jobsOf(5, 6), nil)
	pending(sessions, traces, jobsOf(5, 6), map[int64]int{5: 2})
	sessions.EXPECT().Due(mock.Anything, now, 4).Return(jobsOf(5, 6, 7, 8), nil)
	pending(sessions, traces, jobsOf(7), nil)

	keys, err := w.Due(t.Context(), 2)

	require.NoError(t, err)
	assert.Equal(t, []string{"3/6", "3/7"}, keys)
}

func TestTheWorkGivesFewerEndsOnlyWhenThereAreNoMore(t *testing.T) {
	w, sessions, traces, _ := work(t)
	sessions.EXPECT().Due(mock.Anything, now, 2).Return(jobsOf(5), nil)
	pending(sessions, traces, jobsOf(5), map[int64]int{5: 1})

	keys, err := w.Due(t.Context(), 2)
	require.NoError(t, err)
	assert.Empty(t, keys)

	keys, err = w.Due(t.Context(), 0)
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestTheWorkFailsToFindTheEndsDueWithItsRepositories(t *testing.T) {
	cases := map[string]func(sessions *mocks.Sessions, traces *journalmocks.Traces){
		"the ends due": func(sessions *mocks.Sessions, _ *journalmocks.Traces) {
			sessions.EXPECT().Due(mock.Anything, now, 2).Return(nil, errFailed)
		},
		"a session": func(sessions *mocks.Sessions, _ *journalmocks.Traces) {
			sessions.EXPECT().Due(mock.Anything, now, 2).Return(jobsOf(5), nil)
			sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(session.Session{}, errFailed)
		},
		"its traces": func(sessions *mocks.Sessions, traces *journalmocks.Traces) {
			sessions.EXPECT().Due(mock.Anything, now, 2).Return(jobsOf(5), nil)
			sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(sessionOf(5), nil)
			traces.EXPECT().Pending(mock.Anything, ada, sessionOf(5).Key).Return(0, errFailed)
		},
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			w, sessions, traces, _ := work(t)
			fail(sessions, traces)

			_, err := w.Due(t.Context(), 2)

			require.ErrorIs(t, err, errFailed)
		})
	}
}

func TestTheWorkRunsTheEndOfTheSessionOfAKeyWithThePriorityOfTheEnds(t *testing.T) {
	w, _, _, ender := work(t)
	ender.EXPECT().End(mock.MatchedBy(func(ctx context.Context) bool {
		return jobs.PriorityOf(ctx) == jobs.PrioritySessionEnd
	}), ada, int64(5)).Return(nil)

	require.NoError(t, w.Run(t.Context(), "3/5"))
}

func TestTheWorkRunsTheEndOfASessionGoneAsASuccess(t *testing.T) {
	w, _, _, ender := work(t)
	ender.EXPECT().End(mock.Anything, ada, int64(5)).Return(fmt.Errorf("read: %w", session.ErrSessionNotFound))

	require.NoError(t, w.Run(t.Context(), "3/5"))
}

func TestTheWorkWaitsOutAModelThatCannotBeReached(t *testing.T) {
	w, _, _, ender := work(t)
	ender.EXPECT().End(mock.Anything, ada, int64(5)).Return(fmt.Errorf("ask: %w", model.ErrUnavailable))

	err := w.Run(t.Context(), "3/5")

	require.ErrorIs(t, err, jobs.ErrLater)
	require.ErrorIs(t, err, model.ErrUnavailable)
}

func TestTheWorkHoldsTheSessionsOfAPersonWhoseCredentialsDoNotWork(t *testing.T) {
	w, _, _, ender := work(t)
	ender.EXPECT().End(mock.Anything, ada, int64(5)).Return(fmt.Errorf("ask: %w", model.ErrCredentialsUnavailable))

	err := w.Run(t.Context(), "3/5")

	require.ErrorIs(t, err, jobs.ErrHeld)
	person, _ := jobs.HeldPerson(err)
	assert.Equal(t, ada, person, "a release of the person runs it again")
	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.NotErrorIs(t, err, jobs.ErrLater, "the sessions of the others go on")
}

func TestTheWorkFailsWithItsEnd(t *testing.T) {
	w, _, _, ender := work(t)
	ender.EXPECT().End(mock.Anything, ada, int64(5)).Return(model.ErrFailed)

	err := w.Run(t.Context(), "3/5")

	require.ErrorIs(t, err, model.ErrFailed)
	require.NotErrorIs(t, err, jobs.ErrLater)
}

func TestTheWorkRefusesAKeyThatNamesNoJob(t *testing.T) {
	w, _, _, _ := work(t)

	require.ErrorIs(t, w.Run(t.Context(), "five"), records.ErrInvalidJob)
}
