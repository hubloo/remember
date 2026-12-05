// Package sqlite keeps the index of the memory in the SQLite database of the server: the documents
// in the table documents, their full text in documents_fts, an FTS5 table with external content
// that triggers keep in step with them, and their vectors in vectors.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// errAnotherPerson is returned for a document whose id is the id of a record of another person: a
// mistake of the domain that wrote it, which never gives one person the record of another.
var errAnotherPerson = errors.New("the record is another person's")

// columns are the columns of a document, in the order scanDocument reads them, each prefixed by
// the alias d of the table.
const columns = "d.id, d.kind, d.project, d.organization, d.level, d.state, d.session_agent, d.session_id, " +
	"d.created_at, d.text, d.first_line, d.live"

// documents writes the documents in the unit of work of its Conn, and wakes the embedder once it
// is kept.
type documents struct {
	conn  storesqlite.Conn
	waker jobs.Waker
}

// BindDocuments returns the store.Repository of the Documents of each unit of work, which wake
// the embedder through waker once the unit of work that wrote them is kept.
func BindDocuments(waker jobs.Waker) store.Repository[search.Documents] {
	return storesqlite.Bind(func(conn storesqlite.Conn) search.Documents {
		return &documents{conn: conn, waker: waker}
	})
}

func (r *documents) Put(ctx context.Context, person int64, d search.Document) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if d.ID <= 0 {
		return fmt.Errorf("write a document: the id %d names no record", d.ID)
	}
	// The update keeps the row of another person as it is, and changes no row: the check below
	// tells it from a write.
	result, err := r.conn.ExecContext(ctx, "INSERT INTO documents (id, person_id, kind, project, organization, "+
		"level, state, session_agent, session_id, created_at, text, first_line, live) "+
		"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) "+
		"ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, project = excluded.project, "+
		"organization = excluded.organization, level = excluded.level, state = excluded.state, "+
		"session_agent = excluded.session_agent, session_id = excluded.session_id, "+
		"created_at = excluded.created_at, text = excluded.text, first_line = excluded.first_line, "+
		"live = excluded.live WHERE documents.person_id = excluded.person_id",
		d.ID, person, string(d.Kind), d.Project, d.Organization, string(d.Level), string(d.State),
		d.Session.Agent, d.Session.ID, d.CreatedAt.UnixNano(), d.Text, d.FirstLine, d.Live)
	if err != nil {
		return fmt.Errorf("write a document: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("write a document: %w", err)
	}
	if changed == 0 {
		return fmt.Errorf("write the document %d: %w", d.ID, errAnotherPerson)
	}
	// A document whose text is the one it had keeps its vector: the embedder finds nothing new.
	r.conn.Kept(func() { r.waker.Wake(search.EmbedWorkName) })
	return nil
}

func (r *documents) SetLive(ctx context.Context, person, id int64, live bool, state records.State) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	result, err := r.conn.ExecContext(ctx, "UPDATE documents SET live = ?, state = ? WHERE person_id = ? AND id = ?",
		live, string(state), person, id)
	if err != nil {
		return fmt.Errorf("set whether a document is live: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("set whether a document is live: %w", err)
	}
	if changed == 0 {
		return fmt.Errorf("%w: %d", search.ErrDocumentNotFound, id)
	}
	return nil
}

// Delete deletes the row of the document: the trigger of documents_fts takes its tokens out, and
// the cascade of vectors its vectors.
func (r *documents) Delete(ctx context.Context, person, id int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, "DELETE FROM documents WHERE person_id = ? AND id = ?", person, id); err != nil {
		return fmt.Errorf("delete a document: %w", err)
	}
	return nil
}

// Forgotten writes the ask in the unit of work, so that a purge asked for outlives a stop of the
// server between the forget and the purge: the purge writes the whole index again, a second on an
// index of twenty thousand documents, far longer than a unit of work may hold the write lock, and
// runs in the background once the unit of work is kept. An ask a purge has already covered asks
// again, keeping its place.
func (r *documents) Forgotten(ctx context.Context, person int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, "INSERT INTO index_purges (person_id) VALUES (?) "+
		"ON CONFLICT (person_id) DO UPDATE SET purged = 0", person); err != nil {
		return fmt.Errorf("ask for a purge of the full-text index: %w", err)
	}
	r.conn.Kept(func() { r.waker.Wake(search.PurgeWorkName) })
	return nil
}

// scanDocument reads with scan, the Scan of a row, the columns of a document, then into extra the
// columns that follow them.
func scanDocument(scan func(dest ...any) error, extra ...any) (search.Document, error) {
	var d search.Document
	var kind, level, state string
	var createdAt int64
	dest := append([]any{
		&d.ID, &kind, &d.Project, &d.Organization, &level, &state, &d.Session.Agent, &d.Session.ID,
		&createdAt, &d.Text, &d.FirstLine, &d.Live,
	}, extra...)
	if err := scan(dest...); err != nil {
		return search.Document{}, err //nolint:wrapcheck // each caller says what it read
	}
	d.Kind, d.Level, d.State = store.Kind(kind), records.Level(level), records.State(state)
	d.CreatedAt = time.Unix(0, createdAt).UTC()
	return d, nil
}

// readDocuments returns the documents rows reads, then closes them; each row holds the columns of
// a document.
func readDocuments(rows *sql.Rows) ([]search.Document, error) {
	defer func() { _ = rows.Close() }()
	var docs []search.Document
	for rows.Next() {
		d, err := scanDocument(rows.Scan)
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err() //nolint:wrapcheck // each caller says what it read
}
