package sqlite_test

import (
	"context"
	"testing"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	jobsqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/journal/journaltest"
	"github.com/hubloo/remember/internal/journal/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// open returns a subject of the repository repo gives, on a new database with two people.
func open[R any](t *testing.T, repo store.Repository[R]) journaltest.Subject[R] {
	t.Helper()
	db := sqlitetest.Open(t)
	return journaltest.Subject[R]{
		Store:      storesqlite.New(db, zerolog.Nop()),
		Repository: repo,
		Owner:      sqlitetest.AddPerson(t, db, "owner"),
		Other:      sqlitetest.AddPerson(t, db, "other"),
		Ledger:     jobsqlite.NewLedger(db),
		RemovePerson: func(ctx context.Context, person int64) error {
			_, err := db.ExecContext(ctx, "DELETE FROM people WHERE id = ?", person)
			return err
		},
	}
}

func TestTracesPassTheContract(t *testing.T) {
	journaltest.RunTraces(t, func(t *testing.T) journaltest.Subject[journal.Traces] {
		return open(t, sqlite.Traces)
	})
}

func TestEntriesPassTheContract(t *testing.T) {
	journaltest.RunEntries(t, func(t *testing.T) journaltest.Subject[journal.Entries] {
		return open(t, sqlite.Entries)
	})
}
