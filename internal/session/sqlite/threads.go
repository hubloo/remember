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

// threadColumns are the columns of a Thread, in the order scanThread reads them.
const threadColumns = "id, agent, session_id, machine_id, project_key, project_organization, project_name, " +
	"subject, text, created_at, closed, closed_by_agent, closed_by_session"

// threads keeps the threads in the table threads.
type threads struct {
	conn storesqlite.Conn
}

func newThreads(conn storesqlite.Conn) session.Threads {
	return &threads{conn: conn}
}

func (r *threads) Add(ctx context.Context, person int64, t session.Thread) (int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	if t.ID != 0 {
		return 0, records.ErrIDGiven
	}
	id, err := r.conn.IDs.Next(ctx, person, store.KindThread)
	if err != nil {
		return 0, fmt.Errorf("add a thread: %w", err)
	}
	if _, err := r.conn.ExecContext(ctx, "INSERT INTO threads (person_id, "+threadColumns+") "+
		"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		person, id, t.Session.Agent, t.Session.ID, t.Machine, t.Project.Key, t.Project.Organization,
		t.Project.Name, t.Subject, t.Text, nanos(t.CreatedAt), t.Closed, t.ClosedBy.Agent, t.ClosedBy.ID); err != nil {
		return 0, fmt.Errorf("add a thread: %w", err)
	}
	return id, nil
}

func (r *threads) Get(ctx context.Context, person int64, ids []int64) ([]session.Thread, error) {
	return list(ctx, r.conn, scanThread, "read threads", "SELECT "+threadColumns+" FROM threads "+
		"WHERE person_id = ? AND "+inIDs+" ORDER BY id", person, idList(ids))
}

func (r *threads) Open(ctx context.Context, person int64, projectKey string, since time.Time, limit int) ([]session.Thread, error) {
	if limit == 0 {
		// A negative limit leaves none out.
		limit = -1
	}
	return list(ctx, r.conn, scanThread, "find the open threads of a project", "SELECT "+threadColumns+" FROM threads "+
		"WHERE person_id = ? AND project_key = ? AND closed = 0 AND created_at >= ? "+
		"ORDER BY created_at DESC, id DESC LIMIT ?", person, projectKey, nanos(since), limit)
}

func (r *threads) Close(ctx context.Context, person int64, ids []int64, by records.SessionKey) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, "UPDATE threads SET closed = 1, closed_by_agent = ?, closed_by_session = ? "+
		"WHERE person_id = ? AND closed = 0 AND "+inIDs, by.Agent, by.ID, person, idList(ids)); err != nil {
		return fmt.Errorf("close threads: %w", err)
	}
	return nil
}

func (r *threads) OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error) {
	return list(ctx, r.conn, scanID, "find the threads of sessions",
		"SELECT id FROM threads WHERE person_id = ? AND "+inSessions+" ORDER BY id", person, keyList(sessions))
}

func (r *threads) Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, text string) (int64, bool, error) {
	return findID(ctx, r.conn, "find a thread", "SELECT id FROM threads "+
		"WHERE person_id = ? AND project_key = ? AND created_at = ? AND text = ? ORDER BY id LIMIT 1",
		person, projectKey, nanos(createdAt), text)
}

func (r *threads) Update(ctx context.Context, person int64, t session.Thread) error {
	return change(ctx, r.conn, "rewrite a thread", "UPDATE threads SET subject = ?, text = ? WHERE person_id = ? AND id = ?",
		t.Subject, t.Text, person, t.ID)
}

func (r *threads) Delete(ctx context.Context, person, id int64) error {
	return change(ctx, r.conn, "delete a thread", "DELETE FROM threads WHERE person_id = ? AND id = ?", person, id)
}

// scanThread reads a thread from the columns threadColumns, with the Scan of a row.
func scanThread(scan func(dest ...any) error) (session.Thread, error) {
	var t session.Thread
	var key, organization, name string
	var createdAt int64
	if err := scan(&t.ID, &t.Session.Agent, &t.Session.ID, &t.Machine, &key, &organization, &name,
		&t.Subject, &t.Text, &createdAt, &t.Closed, &t.ClosedBy.Agent, &t.ClosedBy.ID); err != nil {
		return session.Thread{}, err //nolint:wrapcheck // its callers say what they read
	}
	t.Project = projectOf(key, organization, name)
	t.CreatedAt = timeOf(createdAt)
	return t, nil
}
