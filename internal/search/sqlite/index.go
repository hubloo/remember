package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/search"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// maxWords is how many words of a query the full text reads: a query is a few words, and the rest
// of a text pasted whole would only slow the match.
const maxWords = 64

// index reads the documents and their full text, outside units of work.
type index struct {
	conn storesqlite.Conn
}

// NewIndex returns the Index of the documents db keeps.
func NewIndex(db *sql.DB) search.Index {
	return &index{conn: storesqlite.NewConn(db)}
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
