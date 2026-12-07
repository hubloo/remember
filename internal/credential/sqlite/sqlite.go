// Package sqlite keeps the credentials of the people in the SQLite database of the server, in the
// table person_credentials, sealed as the domain gives them; triggers of the table forget the
// credentials a machine gave as the machine is removed, and refuse those a machine removed gives.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/hubloo/remember/internal/credential"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// columns are the columns of a Row, in the order scan reads them.
const columns = "agent, machine_id, sealed, set_at, failed_at, failure, failures"

// repository keeps the rows in person_credentials, outside units of work: each write stands alone.
type repository struct {
	conn storesqlite.Conn
}

// NewRepository returns the Repository whose rows db keeps.
func NewRepository(db *sql.DB) credential.Repository {
	return &repository{conn: storesqlite.NewConn(db)}
}

func (r *repository) Get(ctx context.Context, person int64, agent string) (credential.Row, bool, error) {
	rows, err := r.query(ctx, "read the credentials",
		"SELECT "+columns+" FROM person_credentials WHERE person_id = ? AND agent = ?", person, agent)
	if err != nil || len(rows) == 0 {
		return credential.Row{}, false, err
	}
	return rows[0], true, nil
}

func (r *repository) List(ctx context.Context, person int64) ([]credential.Row, error) {
	return r.query(ctx, "list the credentials",
		"SELECT "+columns+" FROM person_credentials WHERE person_id = ? ORDER BY agent", person)
}

func (r *repository) Put(ctx context.Context, person int64, row credential.Row) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, "INSERT INTO person_credentials (person_id, "+columns+") "+
		"VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (person_id, agent) DO UPDATE SET machine_id = excluded.machine_id, "+
		"sealed = excluded.sealed, set_at = excluded.set_at, failed_at = excluded.failed_at, "+
		"failure = excluded.failure, failures = excluded.failures",
		person, row.Agent, row.Machine, row.Sealed, row.SetAt.UnixNano(), nullTime(row.FailedAt), nullString(string(row.Failure)),
		row.Failures); err != nil {
		// The only trigger that refuses a row of the table refuses a machine removed.
		if errors.Is(err, sqlite3.CONSTRAINT_TRIGGER) {
			return fmt.Errorf("keep the credentials of machine %d: %w", row.Machine, credential.ErrMachineRemoved)
		}
		return fmt.Errorf("keep the credentials: %w", err)
	}
	return nil
}

func (r *repository) Delete(ctx context.Context, person int64, agent string) (bool, error) {
	return r.exec(ctx, "forget the credentials",
		"DELETE FROM person_credentials WHERE person_id = ? AND agent = ?", person, agent)
}

func (r *repository) Fail(ctx context.Context, person int64, agent string, sealed []byte, why credential.Failure, began, at time.Time) (bool, error) {
	return r.exec(ctx, "record a failure of the credentials",
		"UPDATE person_credentials SET failed_at = ?, failure = ?, failures = failures + 1 "+
			"WHERE person_id = ? AND agent = ? AND sealed = ? AND (failures = 0 OR failed_at < ?)",
		at.UnixNano(), string(why), person, agent, sealed, began.UnixNano())
}

func (r *repository) Clear(ctx context.Context, person int64, agent string, sealed []byte) (bool, error) {
	return r.exec(ctx, "forget the failures of the credentials",
		"UPDATE person_credentials SET failed_at = NULL, failure = NULL, failures = 0 "+
			"WHERE person_id = ? AND agent = ? AND sealed = ? AND failures > 0", person, agent, sealed)
}

// exec runs a statement that changes one row at most, and tells whether it changed one; it fails
// saying it could not do what.
func (r *repository) exec(ctx context.Context, what, statement string, args ...any) (bool, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return false, err
	}
	res, err := r.conn.ExecContext(ctx, statement, args...)
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return n > 0, nil
}

// query returns the rows query reads, and fails saying it could not do what.
func (r *repository) query(ctx context.Context, what, query string, args ...any) ([]credential.Row, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer func() { _ = rows.Close() }()
	var all []credential.Row
	for rows.Next() {
		var row credential.Row
		var setAt int64
		var failedAt sql.NullInt64
		var failure sql.NullString
		if err := rows.Scan(&row.Agent, &row.Machine, &row.Sealed, &setAt, &failedAt, &failure, &row.Failures); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		row.SetAt = time.Unix(0, setAt).UTC()
		if failedAt.Valid {
			row.FailedAt = time.Unix(0, failedAt.Int64).UTC()
		}
		row.Failure = credential.Failure(failure.String)
		all = append(all, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return all, nil
}

// nullString is s as a column: NULL for the empty string.
func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// nullTime is t as a column: NULL for the zero time.
func nullTime(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.UnixNano(), Valid: true}
}
