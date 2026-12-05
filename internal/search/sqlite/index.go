package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/search"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// maxWords is how many words of a query the full text reads: a query is a few words, and the rest
// of a text pasted whole would only slow the match.
const maxWords = 64

// slowPurge is how long a purge may hold the write lock, or wait for it, before it is logged as a
// warning: the bound of a slow unit of work, since every write waits for it as for one.
const slowPurge = time.Second

// index reads the documents and their full text outside units of work, and purges the full-text
// index in transactions of its own, whose hold on the write lock it logs to log.
type index struct {
	db   *sql.DB
	conn storesqlite.Conn
	log  zerolog.Logger
	now  func() time.Time
}

// NewIndex returns the Index of the documents db keeps, which logs its purges to log.
func NewIndex(db *sql.DB, log zerolog.Logger) search.Index {
	return newIndex(db, log, time.Now)
}

// newIndex is NewIndex on the time now tells.
func newIndex(db *sql.DB, log zerolog.Logger, now func() time.Time) *index {
	return &index{db: db, conn: storesqlite.NewConn(db), log: log, now: now}
}

// purgingSQL is the statement of Purging. The people set aside are read once, from the attempts the
// runner keeps by the name of the work and the key it gives each person, their id.
const purgingSQL = "SELECT p.person_id FROM index_purges p WHERE p.person_id NOT IN" +
	" (SELECT CAST(a.item_key AS INTEGER) FROM job_attempts a WHERE a.work = ? AND a.set_aside_at IS NOT NULL)" +
	" ORDER BY p.id LIMIT ?"

// Purging orders the people by their ask, so that the person who waits the longest is purged
// first.
func (r *index) Purging(ctx context.Context, limit int) ([]int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.conn.QueryContext(ctx, purgingSQL, search.PurgeWorkName, limit)
	if err != nil {
		return nil, fmt.Errorf("find the people waiting for a purge: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var people []int64
	for rows.Next() {
		var person int64
		if err := rows.Scan(&person); err != nil {
			return nil, fmt.Errorf("find the people waiting for a purge: %w", err)
		}
		people = append(people, person)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the people waiting for a purge: %w", err)
	}
	return people, nil
}

// Purge rebuilds the full-text index. A deletion takes the words of a document out of the pages
// of the index at once (secure-delete, set as the index is made), but the b-tree over the pages of
// each segment keeps, as the key of a page, the first letters of the word that began it: those of
// a forgotten word stay until the segment is written again. optimize writes the segments again
// only when there are two or more, and leaves one alone as it is; rebuild writes the whole index
// again from the documents, which no longer hold what was forgotten, and secure_delete overwrites
// the pages of the old one. The index is one for every person, so a rebuild purges the asks of all:
// it marks them purged, and the run of each of the others drops its ask without a rebuild of its
// own. It runs in the transaction that drops the ask, which takes the write lock as it begins: an
// ask kept before it is purged, and one kept after asks for the next. Every write waits for the
// rebuild, which grows with the index: a second for twenty thousand documents.
func (r *index) Purge(ctx context.Context, person int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	asked := r.now()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		r.measure(person, false, r.now().Sub(asked), 0, err)
		return fmt.Errorf("purge the full-text index: %w", err)
	}
	begun := r.now()
	defer func() { _ = tx.Rollback() }()
	rebuilt, err := r.purge(ctx, tx, person)
	if err == nil {
		err = tx.Commit()
	}
	// A commit that fails undoes the rebuild.
	r.measure(person, rebuilt && err == nil, begun.Sub(asked), r.now().Sub(begun), err)
	if err != nil {
		return fmt.Errorf("purge the full-text index: %w", err)
	}
	return nil
}

// purge drops the ask of the person in tx, after a rebuild unless another purge covered the ask,
// and tells whether it rebuilt the index.
func (r *index) purge(ctx context.Context, tx *sql.Tx, person int64) (bool, error) {
	var purged bool
	err := tx.QueryRowContext(ctx, "SELECT purged FROM index_purges WHERE person_id = ?", person).Scan(&purged)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the ask: %w", err)
	}
	if !purged {
		if _, err := tx.ExecContext(ctx, "INSERT INTO documents_fts (documents_fts) VALUES ('rebuild')"); err != nil {
			return false, fmt.Errorf("rebuild: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE index_purges SET purged = 1"); err != nil {
			return false, fmt.Errorf("mark the asks purged: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM index_purges WHERE person_id = ?", person); err != nil {
		return false, fmt.Errorf("drop the ask: %w", err)
	}
	return !purged, nil
}

// measure logs a purge that rebuilt the index, at debug level, with how long it held the write
// lock and waited for it; and at warn level any purge that held it or waited for it past
// slowPurge, as a slow unit of work is. It logs nothing of the documents.
func (r *index) measure(person int64, rebuilt bool, waited, held time.Duration, failed error) {
	slow := waited >= slowPurge || held >= slowPurge
	if !slow && !rebuilt {
		return
	}
	level := zerolog.DebugLevel
	if slow {
		level = zerolog.WarnLevel
	}
	r.log.WithLevel(level).Err(failed).Str("work", search.PurgeWorkName).Int64("person", person).
		Bool("rebuilt", rebuilt).Dur("held", held).Dur("waited", waited).Msg("purge of the full-text index")
}

// Match ranks the documents by bm25, whose frequencies of the words are those of the documents of
// every person: they order the documents of the person, and never let those of another through.
func (r *index) Match(ctx context.Context, person int64, f search.Filter, text string, limit int) ([]int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	query := matchQuery(text)
	if query == "" || limit <= 0 {
		return nil, nil
	}
	condition, args := where(f)
	rows, err := r.conn.QueryContext(ctx, matchSQL(condition), append(append([]any{query, person}, args...), limit)...)
	if err != nil {
		return nil, fmt.Errorf("match the words of a query: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("match the words of a query: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("match the words of a query: %w", err)
	}
	return ids, nil
}

// matchSQL returns the statement of Match, the documents read with condition. The CROSS JOIN
// has SQLite run the full-text query once and read the document of each match; otherwise it may
// read the documents of the person within the filter and run the query again for each, a thousand
// times slower.
func matchSQL(condition string) string {
	return "SELECT d.id FROM documents_fts CROSS JOIN documents d ON d.id = documents_fts.rowid " +
		"WHERE documents_fts MATCH ? AND d.person_id = ? AND " + condition +
		" ORDER BY bm25(documents_fts), d.created_at DESC, d.id DESC LIMIT ?"
}

// matchQuery returns the FTS5 query that matches any word of text: each word a string of its own,
// which FTS5 reads as the words its tokenizer finds in it and never as an operator, a column or a
// prefix. Empty for a text without a word.
func matchQuery(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	if len(words) > maxWords {
		words = words[:maxWords]
	}
	for i, word := range words {
		// A word holds no double quote, which ends a string of FTS5: it is not a letter.
		words[i] = `"` + word + `"`
	}
	return strings.Join(words, " OR ")
}

func (r *index) Documents(ctx context.Context, person int64, ids []int64) ([]search.Document, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.conn.QueryContext(ctx, documentsSQL, jsonIDs(ids), person)
	if err != nil {
		return nil, fmt.Errorf("read documents: %w", err)
	}
	docs, err := readDocuments(rows)
	if err != nil {
		return nil, fmt.Errorf("read documents: %w", err)
	}
	return docs, nil
}

// documentsSQL is the statement of Documents. The + before person_id keeps SQLite from reading
// every document of the person through its index to find the few asked: it reads each by its id.
const documentsSQL = "SELECT " + columns + " FROM documents d " +
	"WHERE d.id IN (SELECT value FROM json_each(?)) AND +d.person_id = ?"

// Projects reads the organization of each project from its documents, which all hold the same:
// the one of their project, or, for a fact of the organization level, the one it holds in, which
// is the same again.
func (r *index) Projects(ctx context.Context, person int64) ([]project.Project, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, "SELECT project, max(organization) FROM documents "+
		"WHERE person_id = ? AND project != '' GROUP BY project ORDER BY project", person)
	if err != nil {
		return nil, fmt.Errorf("list the projects: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var projects []project.Project
	for rows.Next() {
		var p project.Project
		if err := rows.Scan(&p.Key, &p.Organization); err != nil {
			return nil, fmt.Errorf("list the projects: %w", err)
		}
		p.Name = project.NameOf(p.Key)
		projects = append(projects, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the projects: %w", err)
	}
	return projects, nil
}

// jsonIDs returns ids as a JSON array, which json_each reads as one argument however many they are.
func jsonIDs(ids []int64) string {
	b := make([]byte, 0, 1+len(ids)*8)
	b = append(b, '[')
	for i, id := range ids {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, id, 10)
	}
	return string(append(b, ']'))
}
