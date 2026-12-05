package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// facts keeps the facts in the table facts.
type facts struct {
	conn storesqlite.Conn
}

func newFacts(conn storesqlite.Conn) knowledge.Facts {
	return &facts{conn: conn}
}

// factColumns are the columns scanFact reads, in its order.
const factColumns = `id, statement, level, place_key, project_key, project_organization, project_name,
	nature, origin, why, sources, state, replaced_by, created_at`

func (r *facts) Add(ctx context.Context, person int64, f knowledge.Fact) (int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	if f.ID != 0 {
		return 0, fmt.Errorf("add a fact: %w", records.ErrIDGiven)
	}
	id, err := r.conn.IDs.Next(ctx, person, store.KindFact)
	if err != nil {
		return 0, fmt.Errorf("add a fact: %w", err)
	}
	if _, err := r.conn.ExecContext(ctx, `INSERT INTO facts (`+factColumns+`, person_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, f.Statement, string(f.Place.Level), f.Place.Key, f.Project.Key, f.Project.Organization, f.Project.Name,
		string(f.Nature), string(f.Origin), f.Why, encodeIDs(f.Sources), string(f.State), nullID(f.ReplacedBy),
		nanos(f.CreatedAt), person); err != nil {
		return 0, fmt.Errorf("add a fact: %w", err)
	}
	return id, nil
}

func (r *facts) Get(ctx context.Context, person int64, ids []int64) ([]knowledge.Fact, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return r.query(ctx, "get facts", `SELECT `+factColumns+` FROM facts
		WHERE person_id = ? AND id IN (SELECT value FROM json_each(?)) ORDER BY id`,
		person, encodeIDs(ids))
}

func (r *facts) Active(ctx context.Context, person int64, place records.Place) ([]knowledge.Fact, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	found, err := r.query(ctx, "read the active facts of a place", `SELECT `+factColumns+` FROM facts
		WHERE person_id = ? AND level = ? AND place_key = ? AND state = ?
		ORDER BY created_at DESC, id DESC`,
		person, string(place.Level), place.Key, string(records.StateActive))
	if err != nil {
		return nil, err
	}
	// Stable, so that the most recent stay first within a nature.
	slices.SortStableFunc(found, func(a, b knowledge.Fact) int {
		return natureRank(a.Nature) - natureRank(b.Nature)
	})
	return found, nil
}

// natureRank is the place of n in records.Natures; a nature it does not know comes last.
func natureRank(n records.Nature) int {
	if i := slices.Index(records.Natures(), n); i >= 0 {
		return i
	}
	return len(records.Natures())
}

func (r *facts) SetState(ctx context.Context, person, id int64, state records.State, replacedBy int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	return changeOne(ctx, r.conn, "set the state of a fact", knowledge.ErrFactNotFound,
		"UPDATE facts SET state = ?, replaced_by = ? WHERE person_id = ? AND id = ?",
		string(state), nullID(replacedBy), person, id)
}

func (r *facts) AddSources(ctx context.Context, person, id int64, sources []int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	var held string
	err := r.conn.QueryRowContext(ctx, "SELECT sources FROM facts WHERE person_id = ? AND id = ?",
		person, id).Scan(&held)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("add sources to a fact: %w", knowledge.ErrFactNotFound)
	}
	if err != nil {
		return fmt.Errorf("add sources to a fact: %w", err)
	}
	merged, err := decodeIDs(held)
	if err != nil {
		return fmt.Errorf("add sources to a fact: %w", err)
	}
	for _, source := range sources {
		if !slices.Contains(merged, source) {
			merged = append(merged, source)
		}
	}
	if _, err := r.conn.ExecContext(ctx, "UPDATE facts SET sources = ? WHERE person_id = ? AND id = ?",
		encodeIDs(merged), person, id); err != nil {
		return fmt.Errorf("add sources to a fact: %w", err)
	}
	return nil
}

func (r *facts) SourcedBy(ctx context.Context, person, entry int64) ([]int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, `SELECT id FROM facts
		WHERE person_id = ? AND EXISTS (SELECT 1 FROM json_each(facts.sources) WHERE value = ?) ORDER BY id`,
		person, entry)
	if err != nil {
		return nil, fmt.Errorf("find the facts of a source: %w", err)
	}
	ids, err := scanIDs(rows)
	if err != nil {
		return nil, fmt.Errorf("find the facts of a source: %w", err)
	}
	return ids, nil
}

func (r *facts) DropSource(ctx context.Context, person, entry int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, dropSource("facts"), entry, person, entry); err != nil {
		return fmt.Errorf("drop a source of the facts: %w", err)
	}
	return nil
}

func (r *facts) ClearReplacedBy(ctx context.Context, person, forgotten int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, "UPDATE facts SET replaced_by = NULL WHERE person_id = ? AND replaced_by = ?",
		person, forgotten); err != nil {
		return fmt.Errorf("clear the fact that replaced others: %w", err)
	}
	return nil
}

func (r *facts) Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, statement string) (int64, bool, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, false, err
	}
	var id int64
	err := r.conn.QueryRowContext(ctx, `SELECT id FROM facts
		WHERE person_id = ? AND project_key = ? AND created_at = ? AND statement = ? ORDER BY id LIMIT 1`,
		person, projectKey, nanos(createdAt), statement).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("find a fact: %w", err)
	}
	return id, true, nil
}

func (r *facts) Update(ctx context.Context, person int64, f knowledge.Fact) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	return changeOne(ctx, r.conn, "rewrite a fact", knowledge.ErrFactNotFound,
		"UPDATE facts SET statement = ?, why = ? WHERE person_id = ? AND id = ?",
		f.Statement, f.Why, person, f.ID)
}

func (r *facts) Delete(ctx context.Context, person, id int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	return changeOne(ctx, r.conn, "delete a fact", knowledge.ErrFactNotFound,
		"DELETE FROM facts WHERE person_id = ? AND id = ?", person, id)
}

// query returns the facts query reads.
func (r *facts) query(ctx context.Context, what, query string, args ...any) ([]knowledge.Fact, error) {
	rows, err := r.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer func() { _ = rows.Close() }()
	var found []knowledge.Fact
	for rows.Next() {
		f, err := scanFact(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		found = append(found, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return found, nil
}

// scanFact reads a fact from the columns factColumns names.
func scanFact(row *sql.Rows) (knowledge.Fact, error) {
	var f knowledge.Fact
	var sources string
	var replacedBy sql.NullInt64
	var createdAt int64
	if err := row.Scan(&f.ID, &f.Statement, &f.Place.Level, &f.Place.Key, &f.Project.Key, &f.Project.Organization,
		&f.Project.Name, &f.Nature, &f.Origin, &f.Why, &sources, &f.State, &replacedBy, &createdAt); err != nil {
		return knowledge.Fact{}, fmt.Errorf("read a fact: %w", err)
	}
	var err error
	if f.Sources, err = decodeIDs(sources); err != nil {
		return knowledge.Fact{}, err
	}
	f.ReplacedBy = replacedBy.Int64
	f.CreatedAt = fromNanos(createdAt)
	return f, nil
}

// nullID returns the id a column that may name no record holds: NULL for 0.
func nullID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id != 0}
}

// dropSource returns the statement that takes a source out of the sources of every row of table,
// which takes the source, the person and the source again.
func dropSource(table string) string {
	return `UPDATE ` + table + ` SET sources = (
			SELECT json_group_array(value ORDER BY key) FROM json_each(` + table + `.sources) WHERE value <> ?
		) WHERE person_id = ? AND EXISTS (SELECT 1 FROM json_each(` + table + `.sources) WHERE value = ?)`
}

// scanIDs returns the ids rows read, one per row, and closes rows.
func scanIDs(rows *sql.Rows) ([]int64, error) {
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read an id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the ids: %w", err)
	}
	return ids, nil
}
