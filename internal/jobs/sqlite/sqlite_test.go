package sqlite_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/jobs/jobstest"
	"github.com/hubloo/remember/internal/jobs/sqlite"
)

func TestContract(t *testing.T) {
	jobstest.RunLedger(t, func(t *testing.T) jobs.Ledger { return sqlite.NewLedger(sqlitetest.Open(t)) })
}

func TestTheLedgerFailsOnAClosedDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	l := sqlite.NewLedger(db)
	require.NoError(t, db.Close())

	_, listErr := l.List(t.Context(), "journal")
	putErr := l.Put(t.Context(), jobs.Attempts{Work: "journal", Key: "a", Count: 1, NextAt: time.Unix(1_800_000_000, 0)})
	clearErr := l.Clear(t.Context(), "journal", "a")
	_, asideErr := l.SetAside(t.Context())

	require.ErrorContains(t, listErr, "list the attempts")
	require.ErrorContains(t, putErr, "keep the attempts")
	require.ErrorContains(t, clearErr, "clear the attempts")
	require.ErrorContains(t, asideErr, "list the items set aside")
}

func TestTheLedgerFailsOnAttemptsItCannotRead(t *testing.T) {
	db := sqlitetest.Open(t)
	// STRICT keeps a text out of an INTEGER column: a table without it stands for a row the build
	// cannot read.
	_, err := db.ExecContext(t.Context(), "DROP TABLE job_attempts; CREATE TABLE job_attempts "+
		"(work TEXT, item_key TEXT, attempts, last_error_code TEXT, next_at INTEGER, set_aside_at INTEGER); "+
		"INSERT INTO job_attempts VALUES ('journal', 'a', 'many', 'MODEL_FAILED', 0, NULL)")
	require.NoError(t, err)

	_, err = sqlite.NewLedger(db).List(t.Context(), "journal")

	require.ErrorContains(t, err, "list the attempts")
}
