// Package sqlite keeps the facts, the drafts waiting to be merged and the rewrites of forgotten
// records waiting, in the SQLite database of the server. Each repository runs on the Conn of a unit
// of work (storesqlite.Bind), and scopes every query to its person but the reads of the work in the
// background, which return the person and the row of each piece of work alone.
package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/records"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// encodeIDs returns ids as the JSON array a column holds, or a parameter json_each reads: [] for
// none.
func encodeIDs(ids []int64) string {
	words := make([]string, len(ids))
	for i, id := range ids {
		words[i] = strconv.FormatInt(id, 10)
	}
	return "[" + strings.Join(words, ",") + "]"
}

// decodeIDs returns the ids of the JSON array s; nil for none, so that a record read back equals
// the one written without them.
func decodeIDs(s string) ([]int64, error) {
	var ids []int64
	if err := json.Unmarshal([]byte(s), &ids); err != nil {
		return nil, fmt.Errorf("read a list of ids: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return ids, nil
}

// nanos returns t as the database keeps it: Unix nanoseconds in UTC.
func nanos(t time.Time) int64 {
	return t.UTC().UnixNano()
}

// fromNanos returns the time n, as nanos keeps it, in UTC.
func fromNanos(n int64) time.Time {
	return time.Unix(0, n).UTC()
}

// changeOne runs a statement that changes, or deletes, one row, and returns notFound when it
// changed none.
func changeOne(ctx context.Context, conn storesqlite.Conn, what string, notFound error, query string, args ...any) error {
	result, err := conn.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if changed, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	} else if changed == 0 {
		return fmt.Errorf("%s: %w", what, notFound)
	}
	return nil
}

// due returns the pieces of work waiting in table, each the person and the row of one, the oldest
// first, limit at most: the one read across people, which reads nothing the rows hold. It leaves
// out those the runner of work set aside (job_attempts), by the key records.Job gives each, and
// those the conditions and, on the row w, leave out.
func due(ctx context.Context, conn storesqlite.Conn, what, table, work string, limit int, and ...string) ([]records.Job, error) {
	rows, err := conn.QueryContext(ctx, `SELECT w.person_id, w.id FROM `+table+` AS w WHERE NOT EXISTS (
		SELECT 1 FROM job_attempts AS a WHERE a.work = ? AND a.item_key = w.person_id || '/' || w.id
		AND a.set_aside_at IS NOT NULL) `+strings.Join(and, " ")+` ORDER BY w.id LIMIT ?`, work, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer func() { _ = rows.Close() }()
	var jobs []records.Job
	for rows.Next() {
		var j records.Job
		if err := rows.Scan(&j.Person, &j.ID); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return jobs, nil
}
