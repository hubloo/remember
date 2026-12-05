package sqlite

import (
	"context"
	"database/sql"
)

// Conn is what a repository runs its statements on: the database itself (*sql.DB), outside any
// unit of work, or the transaction of a unit of work (*sql.Tx), whose writes land together.
type Conn interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

var (
	_ Conn = (*sql.DB)(nil)
	_ Conn = (*sql.Tx)(nil)
)
