package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// entries keeps the journal entries in the table entries.
type entries struct {
	conn storesqlite.Conn
}

func newEntries(conn storesqlite.Conn) journal.Entries {
	return &entries{conn: conn}
}

// entryColumns are the columns scanEntry reads, in its order.
const entryColumns = `id, agent, session_id, turn_index, machine_id, project_key, project_organization,
	project_name, genre, line, why, files, created_at`

func (r *entries) Add(ctx context.Context, person int64, e journal.Entry) (int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	if e.ID != 0 {
		return 0, records.ErrIDGiven
	}
	files, err := json.Marshal(nonNil(e.Files))
	if err != nil {
		return 0, fmt.Errorf("encode the files of an entry: %w", err)
	}
	id, err := r.conn.IDs.Next(ctx, person, store.KindJournalEntry)
	if err != nil {
		return 0, err
	}
	if _, err := r.conn.ExecContext(ctx, `INSERT INTO entries
		(id, person_id, agent, session_id, turn_index, machine_id, project_key, project_organization,
		project_name, genre, line, why, files, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, person, e.Session.Agent, e.Session.ID, nullable(int64(e.Turn)), nullable(e.Machine),
		e.Project.Key, e.Project.Organization, e.Project.Name, string(e.Genre), e.Line, e.Why,
		string(files), unixNano(e.CreatedAt)); err != nil {
		return 0, fmt.Errorf("write an entry: %w", err)
	}
	return id, nil
}

func (r *entries) Get(ctx context.Context, person int64, ids []int64) ([]journal.Entry, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode the ids of entries: %w", err)
	}
	return r.query(ctx, "SELECT "+entryColumns+` FROM entries
		WHERE person_id = ? AND id IN (SELECT value FROM json_each(?))`, person, string(list))
}

func (r *entries) OfTurns(ctx context.Context, person int64, session records.SessionKey, after, upTo int) ([]journal.Entry, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	return r.query(ctx, "SELECT "+entryColumns+` FROM entries
		WHERE person_id = ? AND agent = ? AND session_id = ? AND turn_index > ? AND turn_index <= ?
		ORDER BY turn_index, id`, person, session.Agent, session.ID, after, upTo)
}

func (r *entries) OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	type key struct {
		Agent string `json:"agent"`
		ID    string `json:"id"`
	}
	var keys []key
	for _, s := range sessions {
		// The zero session is none: it names no entry, not those restored without a session.
		if !s.IsZero() {
			keys = append(keys, key{Agent: s.Agent, ID: s.ID})
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(keys)
	if err != nil {
		return nil, fmt.Errorf("encode the sessions of entries: %w", err)
	}
	rows, err := r.conn.QueryContext(ctx, `SELECT DISTINCT e.id FROM json_each(?) AS s
		JOIN entries AS e ON e.person_id = ? AND e.agent = json_extract(s.value, '$.agent')
			AND e.session_id = json_extract(s.value, '$.id')
		ORDER BY e.id`, string(list), person)
	if err != nil {
		return nil, fmt.Errorf("find the entries of sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("find the entries of sessions: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the entries of sessions: %w", err)
	}
	return ids, nil
}

func (r *entries) Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, line string) (int64, bool, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, false, err
	}
	var id int64
	err := r.conn.QueryRowContext(ctx, `SELECT id FROM entries
		WHERE person_id = ? AND project_key = ? AND created_at = ? AND line = ?
		ORDER BY id LIMIT 1`, person, projectKey, unixNano(createdAt), line).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("find an entry: %w", err)
	}
	return id, true, nil
}

func (r *entries) Update(ctx context.Context, person int64, e journal.Entry) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	result, err := r.conn.ExecContext(ctx, "UPDATE entries SET line = ?, why = ? WHERE id = ? AND person_id = ?",
		e.Line, e.Why, e.ID, person)
	if err != nil {
		return fmt.Errorf("rewrite an entry: %w", err)
	}
	return affected(result, "rewrite an entry", records.ErrNotFound)
}

func (r *entries) Delete(ctx context.Context, person, id int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	result, err := r.conn.ExecContext(ctx, "DELETE FROM entries WHERE id = ? AND person_id = ?", id, person)
	if err != nil {
		return fmt.Errorf("delete an entry: %w", err)
	}
	return affected(result, "delete an entry", records.ErrNotFound)
}

// query returns the entries of a SELECT of entryColumns.
func (r *entries) query(ctx context.Context, query string, args ...any) ([]journal.Entry, error) {
	rows, err := r.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var found []journal.Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read entries: %w", err)
	}
	return found, nil
}

func scanEntry(rows *sql.Rows) (journal.Entry, error) {
	var (
		e             journal.Entry
		turn, machine sql.NullInt64
		genre, files  string
		createdAt     int64
	)
	if err := rows.Scan(&e.ID, &e.Session.Agent, &e.Session.ID, &turn, &machine, &e.Project.Key,
		&e.Project.Organization, &e.Project.Name, &genre, &e.Line, &e.Why, &files, &createdAt); err != nil {
		return journal.Entry{}, fmt.Errorf("read an entry: %w", err)
	}
	e.Turn, e.Machine = int(turn.Int64), machine.Int64
	e.Genre = records.Genre(genre)
	e.CreatedAt = fromUnixNano(createdAt)
	if err := json.Unmarshal([]byte(files), &e.Files); err != nil {
		return journal.Entry{}, fmt.Errorf("decode the files of an entry: %w", err)
	}
	if len(e.Files) == 0 {
		e.Files = nil
	}
	return e, nil
}

// affected returns records.ErrNotFound when result changed no row: no entry of the person.
func affected(result sql.Result, doing string, notFound error) error {
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", doing, err)
	}
	if n == 0 {
		return notFound
	}
	return nil
}

// nullable returns NULL for 0, which an entry restored without it has.
func nullable(n int64) sql.NullInt64 {
	return sql.NullInt64{Int64: n, Valid: n != 0}
}

// nonNil returns files, or an empty list for none, which JSON writes [] rather than null.
func nonNil(files []string) []string {
	if files == nil {
		return []string{}
	}
	return files
}
