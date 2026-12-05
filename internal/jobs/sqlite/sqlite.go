// Package sqlite keeps the attempts of the work in the background in the SQLite database of the
// server, in the table job_attempts.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/jobs"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// columns are the columns of an Attempts, in the order scan reads them.
const columns = "work, item_key, attempts, last_error_code, next_at, set_aside_at"

// ledger keeps the attempts in job_attempts, outside units of work: the runner records the end of
// each run alone, after the unit of work of its item.
type ledger struct {
	conn storesqlite.Conn
}

// NewLedger returns the Ledger whose attempts db keeps.
func NewLedger(db *sql.DB) jobs.Ledger {
	return &ledger{conn: storesqlite.NewConn(db)}
}

func (l *ledger) List(ctx context.Context, work string) ([]jobs.Attempts, error) {
	return l.query(ctx, "list the attempts",
		"SELECT "+columns+" FROM job_attempts WHERE work = ? ORDER BY item_key", work)
}

func (l *ledger) Put(ctx context.Context, a jobs.Attempts) error {
	if err := l.conn.Outside(ctx); err != nil {
		return err
	}
	var setAsideAt sql.NullInt64
	if a.SetAside() {
		setAsideAt = sql.NullInt64{Int64: a.SetAsideAt.UnixNano(), Valid: true}
	}
	if _, err := l.conn.ExecContext(ctx, "INSERT INTO job_attempts ("+columns+") VALUES (?, ?, ?, ?, ?, ?) "+
		"ON CONFLICT (work, item_key) DO UPDATE SET attempts = excluded.attempts, "+
		"last_error_code = excluded.last_error_code, next_at = excluded.next_at, set_aside_at = excluded.set_aside_at",
		a.Work, a.Key, a.Count, a.Error, a.NextAt.UnixNano(), setAsideAt); err != nil {
		return fmt.Errorf("keep the attempts: %w", err)
	}
	return nil
}

func (l *ledger) Clear(ctx context.Context, work, key string) error {
	if err := l.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := l.conn.ExecContext(ctx, "DELETE FROM job_attempts WHERE work = ? AND item_key = ?", work, key); err != nil {
		return fmt.Errorf("clear the attempts: %w", err)
	}
	return nil
}

func (l *ledger) SetAside(ctx context.Context) ([]jobs.Attempts, error) {
	return l.query(ctx, "list the items set aside",
		"SELECT "+columns+" FROM job_attempts WHERE set_aside_at IS NOT NULL ORDER BY set_aside_at, work, item_key")
}

// query returns the Attempts query reads, and fails saying it could not do what.
func (l *ledger) query(ctx context.Context, what, query string, args ...any) ([]jobs.Attempts, error) {
	if err := l.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := l.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer func() { _ = rows.Close() }()
	var all []jobs.Attempts
	for rows.Next() {
		var a jobs.Attempts
		var nextAt int64
		var setAsideAt sql.NullInt64
		if err := rows.Scan(&a.Work, &a.Key, &a.Count, &a.Error, &nextAt, &setAsideAt); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		a.NextAt = time.Unix(0, nextAt).UTC()
		if setAsideAt.Valid {
			a.SetAsideAt = time.Unix(0, setAsideAt.Int64).UTC()
		}
		all = append(all, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return all, nil
}
