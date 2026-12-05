package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// rewrites keeps the rewrites of forgotten records waiting in the table rewrites.
type rewrites struct {
	conn storesqlite.Conn
}

func newRewrites(conn storesqlite.Conn) knowledge.Rewrites {
	return &rewrites{conn: conn}
}

func (r *rewrites) Add(ctx context.Context, person int64, w knowledge.Rewrite) (int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	fields, err := json.Marshal(w.Forgotten.Fields)
	if err != nil {
		return 0, fmt.Errorf("add a rewrite: %w", err)
	}
	var id int64
	if err := r.conn.QueryRowContext(ctx, `INSERT INTO rewrites (person_id, forgotten_id, forgotten_kind,
		forgotten_agent, forgotten_session, forgotten_fields, records) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		person, w.Forgotten.ID, string(w.Forgotten.Kind), w.Forgotten.Session.Agent, w.Forgotten.Session.ID,
		string(fields), encodeIDs(w.Records)).Scan(&id); err != nil {
		return 0, fmt.Errorf("add a rewrite: %w", err)
	}
	return id, nil
}

func (r *rewrites) Get(ctx context.Context, person, id int64) (knowledge.Rewrite, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return knowledge.Rewrite{}, err
	}
	w := knowledge.Rewrite{ID: id}
	var kind, fields, ids string
	err := r.conn.QueryRowContext(ctx, `SELECT forgotten_id, forgotten_kind, forgotten_agent, forgotten_session,
		forgotten_fields, records FROM rewrites WHERE person_id = ? AND id = ?`, person, id).Scan(
		&w.Forgotten.ID, &kind, &w.Forgotten.Session.Agent, &w.Forgotten.Session.ID, &fields, &ids)
	if errors.Is(err, sql.ErrNoRows) {
		return knowledge.Rewrite{}, fmt.Errorf("get a rewrite: %w", knowledge.ErrRewriteNotFound)
	}
	if err != nil {
		return knowledge.Rewrite{}, fmt.Errorf("get a rewrite: %w", err)
	}
	w.Forgotten.Kind = store.Kind(kind)
	if err := json.Unmarshal([]byte(fields), &w.Forgotten.Fields); err != nil {
		return knowledge.Rewrite{}, fmt.Errorf("get a rewrite: read the text it keeps: %w", err)
	}
	if w.Records, err = decodeIDs(ids); err != nil {
		return knowledge.Rewrite{}, fmt.Errorf("get a rewrite: %w", err)
	}
	return w, nil
}

func (r *rewrites) Delete(ctx context.Context, person, id int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	return changeOne(ctx, r.conn, "delete a rewrite", knowledge.ErrRewriteNotFound,
		"DELETE FROM rewrites WHERE person_id = ? AND id = ?", person, id)
}

func (r *rewrites) Due(ctx context.Context, limit int) ([]records.Job, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	return due(ctx, r.conn, "find the rewrites waiting", "rewrites", knowledge.RewriteWorkName, limit)
}
