package sqlite

import (
	"database/sql"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/jobs"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/session/sessiontest"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// Repositories returns the repositories bound to the units of work of a store of db.
func Repositories(db *sql.DB) sessiontest.Repositories {
	return sessiontest.Repositories{
		Store:     storesqlite.New(db, zerolog.Nop()),
		Sessions:  storesqlite.Bind(newSessions),
		Journal:   storesqlite.Bind(newJournalSessions),
		Summaries: storesqlite.Bind(newSummaries),
		Threads:   storesqlite.Bind(newThreads),
		AddPerson: func(t *testing.T, name string) int64 {
			t.Helper()
			return sqlitetest.AddPerson(t, db, name)
		},
		SetAside: func(t *testing.T, work, key string) {
			t.Helper()
			at := time.Unix(1_800_000_000, 0).UTC()
			require.NoError(t, jobssqlite.NewLedger(db).Put(t.Context(), jobs.Attempts{
				Work: work, Key: key, Count: jobs.MaxAttempts, Error: "MODEL_FAILED", NextAt: at, SetAsideAt: at,
			}))
		},
	}
}

// Outside returns the repositories on db, outside units of work.
func Outside(db *sql.DB) (session.Sessions, session.Summaries, session.Threads) {
	conn := storesqlite.NewConn(db)
	return newSessions(conn), newSummaries(conn), newThreads(conn)
}
