package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/session/sessiontest"
	"github.com/hubloo/remember/internal/session/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var (
	at  = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	key = records.SessionKey{Agent: "claude-code", ID: "a1"}
)

func TestContract(t *testing.T) {
	sessiontest.Run(t, func(t *testing.T) sessiontest.Repositories {
		return sqlite.Repositories(sqlitetest.Open(t))
	})
}

func TestTheRepositoriesOutsideUnitsOfWorkRefuseTheContextOfOne(t *testing.T) {
	db := sqlitetest.Open(t)
	sessions, summaries, threads := sqlite.Outside(db)

	require.NoError(t, storesqlite.New(db, zerolog.Nop()).WithTx(t.Context(), func(ctx context.Context, _ store.Tx) error {
		for _, err := range failures(ctx, sessions, summaries, threads) {
			require.ErrorIs(t, err, store.ErrNested)
		}
		return nil
	}))
}

func TestTheRepositoriesSayWhatFailedOnAClosedDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	sessions, summaries, threads := sqlite.Outside(db)
	require.NoError(t, db.Close())

	for _, err := range failures(t.Context(), sessions, summaries, threads) {
		require.ErrorContains(t, err, "sql: database is closed")
	}
}

// failures calls every method of the repositories, and returns what each failed with.
func failures(ctx context.Context, sessions session.Sessions, summaries session.Summaries, threads session.Threads) []error {
	keys := []records.SessionKey{key}
	_, receive := sessions.Receive(ctx, 1, journal.Turn{Session: key, Index: 1, ReceivedAt: at})
	_, get := sessions.Get(ctx, 1, 1)
	_, find := sessions.Find(ctx, 1, key)
	_, askEnd := sessions.AskEnd(ctx, 1, key, 1)
	ended := sessions.Ended(ctx, 1, 1, 1)
	_, due := sessions.Due(ctx, at, 1)
	_, addSummary := summaries.Add(ctx, 1, session.Summary{Text: "Failed.", CreatedAt: at})
	_, getSummaries := summaries.Get(ctx, 1, []int64{1})
	_, _, latest := summaries.Latest(ctx, 1, key)
	_, summariesOf := summaries.OfSessions(ctx, 1, keys)
	_, _, findSummary := summaries.Find(ctx, 1, "", at, "Failed.")
	updateSummary := summaries.Update(ctx, 1, session.Summary{ID: 1, Text: "Failed."})
	deleteSummary := summaries.Delete(ctx, 1, 1)
	_, addThread := threads.Add(ctx, 1, session.Thread{Subject: "Failed", Text: "Failed.", CreatedAt: at})
	_, getThreads := threads.Get(ctx, 1, []int64{1})
	_, open := threads.Open(ctx, 1, "", at, 0)
	closeThreads := threads.Close(ctx, 1, []int64{1}, key)
	_, threadsOf := threads.OfSessions(ctx, 1, keys)
	_, _, findThread := threads.Find(ctx, 1, "", at, "Failed.")
	updateThread := threads.Update(ctx, 1, session.Thread{ID: 1, Subject: "Failed", Text: "Failed."})
	deleteThread := threads.Delete(ctx, 1, 1)
	return []error{
		receive, get, find, askEnd, ended, due,
		addSummary, getSummaries, latest, summariesOf, findSummary, updateSummary, deleteSummary,
		addThread, getThreads, open, closeThreads, threadsOf, findThread, updateThread, deleteThread,
	}
}
