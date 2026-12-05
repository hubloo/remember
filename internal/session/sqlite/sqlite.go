// Package sqlite keeps the sessions, their summaries and their threads in the SQLite database of
// the server, in the tables sessions, session_summaries and threads.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// nanos is t as the tables keep it: Unix nanoseconds, in UTC. The zero time, which no record
// keeps, is the earliest of them.
func nanos(t time.Time) int64 {
	if t.IsZero() {
		return math.MinInt64
	}
	return t.UnixNano()
}

// timeOf is the time the tables keep as n Unix nanoseconds.
func timeOf(n int64) time.Time {
	return time.Unix(0, n).UTC()
}

// idList is ids as one parameter, a JSON array, which json_each reads: one statement whatever the
// number of ids, within the bound SQLite sets on the parameters of a statement.
func idList(ids []int64) string {
	return jsonList(ids)
}

// keyList is the session keys of sessions as one parameter, a JSON array of [agent, id] pairs.
func keyList(sessions []records.SessionKey) string {
	pairs := make([][2]string, len(sessions))
	for i, k := range sessions {
		pairs[i] = [2]string{k.Agent, k.ID}
	}
	return jsonList(pairs)
}

// jsonList is values as a JSON array, empty for none.
func jsonList[T int64 | [2]string](values []T) string {
	if values == nil {
		values = []T{}
	}
	// Numbers and strings always encode.
	encoded, _ := json.Marshal(values)
	return string(encoded)
}

// inIDs is the condition on the column id of the ids of the parameter idList makes.
const inIDs = "id IN (SELECT value FROM json_each(?))"

// inSessions is the condition on the columns agent and session_id of the sessions of the
// parameter keyList makes.
const inSessions = "(agent, session_id) IN (SELECT value ->> 0, value ->> 1 FROM json_each(?))"

// projectOf is the project the columns project_key, project_organization and project_name keep.
func projectOf(key, organization, name string) project.Project {
	return project.Project{Key: key, Organization: organization, Name: name}
}

// list returns the rows query reads with args on conn, each read with read; what says what it
// reads.
func list[T any](ctx context.Context, conn storesqlite.Conn, read func(scan func(dest ...any) error) (T, error),
	what, query string, args ...any,
) ([]T, error) {
	if err := conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return collect(rows, read, what)
}

// findID returns the id of the one row query finds with args on conn; false for none. what says
// what it looks for.
func findID(ctx context.Context, conn storesqlite.Conn, what, query string, args ...any) (int64, bool, error) {
	if err := conn.Outside(ctx); err != nil {
		return 0, false, err
	}
	var id int64
	err := conn.QueryRowContext(ctx, query, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", what, err)
	}
	return id, true, nil
}

// change runs query with args on conn, which changes one record, and returns records.ErrNotFound
// when it changed none; what says what it does.
func change(ctx context.Context, conn storesqlite.Conn, what, query string, args ...any) error {
	if err := conn.Outside(ctx); err != nil {
		return err
	}
	res, err := conn.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	changed, err := affected(res)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if !changed {
		return records.ErrNotFound
	}
	return nil
}

// collect reads every row of rows with read, and closes them; what says what failed.
func collect[T any](rows *sql.Rows, read func(scan func(dest ...any) error) (T, error), what string) ([]T, error) {
	defer func() { _ = rows.Close() }()
	var all []T
	for rows.Next() {
		item, err := read(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		all = append(all, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return all, nil
}

// scanID reads the column id of a row.
func scanID(scan func(dest ...any) error) (int64, error) {
	var id int64
	err := scan(&id)
	return id, err //nolint:wrapcheck // its callers say what they read
}

// affected returns whether res changed a row.
func affected(res sql.Result) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return false, err //nolint:wrapcheck // its callers say what they changed
	}
	return n > 0, nil
}
