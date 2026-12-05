package jobstest_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/jobs/jobstest"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/records"
)

// notesSchema is the table of a domain of the tests, whose rows wait for its work.
const notesSchema = `CREATE TABLE notes (
	id INTEGER PRIMARY KEY,
	person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE
) STRICT`

// notes is a Work as a domain writes one: its items are the rows of its table, each named by its
// person and its row, and it leaves out those the runner set aside.
type notes struct {
	db *sql.DB
}

func (*notes) Name() string { return "notes.write" }

func (n *notes) Due(ctx context.Context, limit int) ([]string, error) {
	rows, err := n.db.QueryContext(ctx, `SELECT person_id, id FROM notes AS n WHERE NOT EXISTS (
		SELECT 1 FROM job_attempts AS a WHERE a.work = ? AND a.item_key = n.person_id || '/' || n.id
		AND a.set_aside_at IS NOT NULL) ORDER BY id LIMIT ?`, n.Name(), limit)
	if err != nil {
		return nil, fmt.Errorf("find the notes due: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var keys []string
	for rows.Next() {
		var job records.Job
		if err := rows.Scan(&job.Person, &job.ID); err != nil {
			return nil, fmt.Errorf("find the notes due: %w", err)
		}
		keys = append(keys, job.Key())
	}
	return keys, rows.Err()
}

func (n *notes) Run(ctx context.Context, key string) error {
	job, err := records.ParseJob(key)
	if err != nil {
		return err
	}
	if _, err := n.db.ExecContext(ctx, "DELETE FROM notes WHERE person_id = ? AND id = ?", job.Person, job.ID); err != nil {
		return fmt.Errorf("write a note: %w", err)
	}
	return nil
}

func TestAWorkOverTheTablesOfItsDomainPassesTheContract(t *testing.T) {
	jobstest.RunWork(t, func(t *testing.T) jobstest.Subject {
		db := sqlitetest.Open(t)
		_, err := db.ExecContext(t.Context(), notesSchema)
		require.NoError(t, err)
		person := sqlitetest.AddPerson(t, db, "owner")
		return jobstest.Subject{
			Work: &notes{db: db},
			Queue: func(t *testing.T) string {
				var id int64
				require.NoError(t, db.QueryRowContext(t.Context(),
					"INSERT INTO notes (person_id) VALUES (?) RETURNING id", person).Scan(&id))
				return records.Job{Person: person, ID: id}.Key()
			},
			Ledger: jobssqlite.NewLedger(db),
		}
	})
}
