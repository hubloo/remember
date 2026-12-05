package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// summaryColumns are the columns of a Summary, in the order scanSummary reads them.
const summaryColumns = "id, agent, session_id, machine_id, project_key, project_organization, project_name, " +
	"text, created_at"

// summaries keeps the summaries in the table session_summaries.
type summaries struct {
	conn storesqlite.Conn
}

func newSummaries(conn storesqlite.Conn) session.Summaries {
	return &summaries{conn: conn}
}

func (r *summaries) Add(ctx context.Context, person int64, s session.Summary) (int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	if s.ID != 0 {
		return 0, records.ErrIDGiven
	}
	id, err := r.conn.IDs.Next(ctx, person, store.KindSessionSummary)
	if err != nil {
		return 0, fmt.Errorf("add a summary: %w", err)
	}
	if _, err := r.conn.ExecContext(ctx, "INSERT INTO session_summaries (person_id, "+summaryColumns+") "+
		"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		person, id, s.Session.Agent, s.Session.ID, s.Machine, s.Project.Key, s.Project.Organization,
		s.Project.Name, s.Text, nanos(s.CreatedAt)); err != nil {
		return 0, fmt.Errorf("add a summary: %w", err)
	}
	return id, nil
}

func (r *summaries) Get(ctx context.Context, person int64, ids []int64) ([]session.Summary, error) {
	return list(ctx, r.conn, scanSummary, "read summaries", "SELECT "+summaryColumns+" FROM session_summaries "+
		"WHERE person_id = ? AND "+inIDs+" ORDER BY id", person, idList(ids))
}

func (r *summaries) Latest(ctx context.Context, person int64, key records.SessionKey) (session.Summary, bool, error) {
	latest, err := list(ctx, r.conn, scanSummary, "find the latest summary of a session", "SELECT "+summaryColumns+
		" FROM session_summaries WHERE person_id = ? AND agent = ? AND session_id = ? "+
		"ORDER BY created_at DESC, id DESC LIMIT 1", person, key.Agent, key.ID)
	if err != nil || len(latest) == 0 {
		return session.Summary{}, false, err
	}
	return latest[0], true, nil
}

func (r *summaries) OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error) {
	return list(ctx, r.conn, scanID, "find the summaries of sessions",
		"SELECT id FROM session_summaries WHERE person_id = ? AND "+inSessions+" ORDER BY id", person, keyList(sessions))
}

func (r *summaries) Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, text string) (int64, bool, error) {
	return findID(ctx, r.conn, "find a summary", "SELECT id FROM session_summaries "+
		"WHERE person_id = ? AND project_key = ? AND created_at = ? AND text = ? ORDER BY id LIMIT 1",
		person, projectKey, nanos(createdAt), text)
}

func (r *summaries) Update(ctx context.Context, person int64, s session.Summary) error {
	return change(ctx, r.conn, "rewrite a summary", "UPDATE session_summaries SET text = ? WHERE person_id = ? AND id = ?",
		s.Text, person, s.ID)
}

func (r *summaries) Delete(ctx context.Context, person, id int64) error {
	return change(ctx, r.conn, "delete a summary", "DELETE FROM session_summaries WHERE person_id = ? AND id = ?",
		person, id)
}

// scanSummary reads a summary from the columns summaryColumns, with the Scan of a row.
func scanSummary(scan func(dest ...any) error) (session.Summary, error) {
	var s session.Summary
	var key, organization, name string
	var createdAt int64
	if err := scan(&s.ID, &s.Session.Agent, &s.Session.ID, &s.Machine, &key, &organization, &name,
		&s.Text, &createdAt); err != nil {
		return session.Summary{}, err //nolint:wrapcheck // its callers say what they read
	}
	s.Project = projectOf(key, organization, name)
	s.CreatedAt = timeOf(createdAt)
	return s, nil
}
