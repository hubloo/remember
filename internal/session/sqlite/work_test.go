package sqlite_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/jobs/jobstest"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/journal"
	journalmocks "github.com/hubloo/remember/internal/journal/mocks"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/session/sqlite"
	"github.com/hubloo/remember/internal/store"
)

// TestTheWorkOfTheEnds holds the work of the ends, on the sessions of a database, to the contract
// of a work. Its sessions have no trace pending and no entry, which ends them without a model.
func TestTheWorkOfTheEnds(t *testing.T) {
	jobstest.RunWork(t, func(t *testing.T) jobstest.Subject {
		db := sqlitetest.Open(t)
		r := sqlite.Repositories(db)
		ada := r.AddPerson(t, "ada")
		traces, entries := journalmocks.NewTraces(t), journalmocks.NewEntries(t)
		traces.EXPECT().Pending(mock.Anything, ada, mock.Anything).Return(0, nil).Maybe()
		entries.EXPECT().OfTurns(mock.Anything, ada, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		ender := session.NewEnder(session.EnderParams{
			Store:     r.Store,
			Sessions:  r.Sessions,
			Summaries: r.Summaries,
			Threads:   r.Threads,
			Traces:    func(store.Tx) journal.Traces { return traces },
			Entries:   func(store.Tx) journal.Entries { return entries },
		})
		queued := 0
		return jobstest.Subject{
			Work: session.NewEndWork(session.WorkParams{
				Store:    r.Store,
				Sessions: r.Sessions,
				Traces:   func(store.Tx) journal.Traces { return traces },
				Ender:    ender,
			}),
			Queue: func(t *testing.T) string {
				t.Helper()
				queued++
				key := records.SessionKey{Agent: journal.ClaudeCode, ID: fmt.Sprint("s", queued)}
				var job records.Job
				require.NoError(t, r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
					_, err := r.Sessions(tx).Receive(ctx, ada, journal.Turn{
						Session: key, Index: 1, ReceivedAt: at.Add(time.Duration(queued) * time.Second),
					})
					require.NoError(t, err)
					_, err = r.Sessions(tx).AskEnd(ctx, ada, key, 1)
					require.NoError(t, err)
					s, err := r.Sessions(tx).Find(ctx, ada, key)
					job = records.Job{Person: ada, ID: s.ID}
					return err
				}))
				return job.Key()
			},
			Ledger: jobssqlite.NewLedger(db),
		}
	})
}
