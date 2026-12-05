package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/records"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// drafts keeps the drafts waiting to be merged in the table drafts.
type drafts struct {
	conn storesqlite.Conn
}

func newDrafts(conn storesqlite.Conn) knowledge.Drafts {
	return &drafts{conn: conn}
}

func (r *drafts) Add(ctx context.Context, person int64, d knowledge.Draft) (int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	var id int64
	if err := r.conn.QueryRowContext(ctx, `INSERT INTO drafts (person_id, statement, level, place_key, project_key,
		project_organization, project_name, nature, origin, why, sources, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		person, d.Statement, string(d.Place.Level), d.Place.Key, d.Project.Key, d.Project.Organization, d.Project.Name,
		string(d.Nature), string(d.Origin), d.Why, encodeIDs(d.Sources), nanos(d.CreatedAt)).Scan(&id); err != nil {
		return 0, fmt.Errorf("add a draft: %w", err)
	}
	return id, nil
}

func (r *drafts) Get(ctx context.Context, person, id int64) (knowledge.Draft, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return knowledge.Draft{}, err
	}
	var d knowledge.Draft
	var sources string
	var createdAt int64
	err := r.conn.QueryRowContext(ctx, `SELECT id, statement, level, place_key, project_key, project_organization,
		project_name, nature, origin, why, sources, created_at FROM drafts WHERE person_id = ? AND id = ?`,
		person, id).Scan(&d.ID, &d.Statement, &d.Place.Level, &d.Place.Key, &d.Project.Key, &d.Project.Organization,
		&d.Project.Name, &d.Nature, &d.Origin, &d.Why, &sources, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return knowledge.Draft{}, fmt.Errorf("get a draft: %w", knowledge.ErrDraftNotFound)
	}
	if err != nil {
		return knowledge.Draft{}, fmt.Errorf("get a draft: %w", err)
	}
	if d.Sources, err = decodeIDs(sources); err != nil {
		return knowledge.Draft{}, fmt.Errorf("get a draft: %w", err)
	}
	d.CreatedAt = fromNanos(createdAt)
	return d, nil
}

func (r *drafts) SourcedBy(ctx context.Context, person, entry int64) ([]int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, `SELECT id FROM drafts
		WHERE person_id = ? AND EXISTS (SELECT 1 FROM json_each(drafts.sources) WHERE value = ?) ORDER BY id`,
		person, entry)
	if err != nil {
		return nil, fmt.Errorf("find the drafts of a source: %w", err)
	}
	ids, err := scanIDs(rows)
	if err != nil {
		return nil, fmt.Errorf("find the drafts of a source: %w", err)
	}
	return ids, nil
}

func (r *drafts) DropSource(ctx context.Context, person, entry int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, dropSource("drafts"), entry, person, entry); err != nil {
		return fmt.Errorf("drop a source of the drafts: %w", err)
	}
	return nil
}

func (r *drafts) Update(ctx context.Context, person int64, d knowledge.Draft) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	return changeOne(ctx, r.conn, "rewrite a draft", knowledge.ErrDraftNotFound,
		"UPDATE drafts SET statement = ?, why = ? WHERE person_id = ? AND id = ?",
		d.Statement, d.Why, person, d.ID)
}

func (r *drafts) Delete(ctx context.Context, person, id int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	return changeOne(ctx, r.conn, "delete a draft", knowledge.ErrDraftNotFound,
		"DELETE FROM drafts WHERE person_id = ? AND id = ?", person, id)
}

func (r *drafts) Due(ctx context.Context, limit int) ([]records.Job, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	return due(ctx, r.conn, "find the drafts waiting", "drafts", knowledge.MergeWorkName, limit,
		`AND NOT EXISTS (SELECT 1 FROM rewrites AS r, json_each(r.drafts) AS d
			WHERE r.person_id = w.person_id AND d.value = w.id)`)
}
