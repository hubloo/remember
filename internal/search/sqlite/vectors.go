package sqlite

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/hubloo/remember/internal/search"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// unembedded is the condition on the documents d without a vector of the model its argument names.
const unembedded = "NOT EXISTS (SELECT 1 FROM vectors v WHERE v.document_id = d.id AND v.model = ? AND v.person_id = d.person_id)"

// vectors keeps the vectors of the documents, outside units of work: a vector of the embedder is
// kept once its batch is made, without a domain to write it with.
type vectors struct {
	db   *sql.DB
	conn storesqlite.Conn
}

// NewVectors returns the Vectors of the documents db keeps.
func NewVectors(db *sql.DB) search.Vectors {
	return &vectors{db: db, conn: storesqlite.NewConn(db)}
}

// waitingSQL is the statement of Waiting. The people set aside are read once, from the attempts the
// runner keeps by the name of the work and the key it gives each person, their id.
const waitingSQL = "SELECT d.person_id FROM documents d WHERE " + unembedded +
	" AND d.person_id NOT IN (SELECT CAST(a.item_key AS INTEGER) FROM job_attempts a" +
	" WHERE a.work = ? AND a.set_aside_at IS NOT NULL)" +
	" GROUP BY d.person_id ORDER BY min(d.created_at), d.person_id LIMIT ?"

// Waiting orders the people by their oldest document without a vector, so that the person who
// waits the longest is embedded first.
func (r *vectors) Waiting(ctx context.Context, model string, limit int) ([]int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.conn.QueryContext(ctx, waitingSQL, model, search.EmbedWorkName, limit)
	if err != nil {
		return nil, fmt.Errorf("find the people waiting for vectors: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var people []int64
	for rows.Next() {
		var person int64
		if err := rows.Scan(&person); err != nil {
			return nil, fmt.Errorf("find the people waiting for vectors: %w", err)
		}
		people = append(people, person)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the people waiting for vectors: %w", err)
	}
	return people, nil
}

func (r *vectors) Unembedded(ctx context.Context, person int64, model string, limit int) ([]search.Unembedded, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.conn.QueryContext(ctx, "SELECT d.id, d.text FROM documents d WHERE d.person_id = ? AND "+unembedded+
		" ORDER BY d.created_at, d.id LIMIT ?", person, model, limit)
	if err != nil {
		return nil, fmt.Errorf("find the documents without a vector: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var docs []search.Unembedded
	for rows.Next() {
		var d search.Unembedded
		if err := rows.Scan(&d.ID, &d.Text); err != nil {
			return nil, fmt.Errorf("find the documents without a vector: %w", err)
		}
		docs = append(docs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the documents without a vector: %w", err)
	}
	return docs, nil
}

// Put writes the vectors in one transaction of its own, each only if its document is the person's
// and still holds its text.
func (r *vectors) Put(ctx context.Context, person int64, model string, vs []search.Vector) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("keep vectors: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, v := range vs {
		// The WHERE of the SELECT is what lets SQLite read the ON CONFLICT of the INSERT.
		if _, err := tx.ExecContext(ctx, "INSERT INTO vectors (document_id, person_id, model, vector) "+
			"SELECT id, person_id, ?, ? FROM documents WHERE id = ? AND person_id = ? AND text = ? "+
			"ON CONFLICT (document_id, model) DO UPDATE SET vector = excluded.vector",
			model, encode(v.Values), v.ID, person, v.Text); err != nil {
			return fmt.Errorf("keep vectors: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("keep vectors: %w", err)
	}
	return nil
}

// loadSQL is the statement of Load: the vectors of the person and of the model, each with its
// document.
const loadSQL = "SELECT " + columns + ", v.vector FROM vectors v JOIN documents d ON d.id = v.document_id " +
	"WHERE v.person_id = ? AND v.model = ? AND d.person_id = ? ORDER BY d.id"

func (r *vectors) Load(ctx context.Context, person int64, model string) ([]search.Embedded, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, loadSQL, person, model, person)
	if err != nil {
		return nil, fmt.Errorf("load the vectors: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var all []search.Embedded
	for rows.Next() {
		var blob []byte
		d, err := scanDocument(rows.Scan, &blob)
		if err != nil {
			return nil, fmt.Errorf("load the vectors: %w", err)
		}
		values, err := decode(blob)
		if err != nil {
			return nil, fmt.Errorf("load the vector of the document %d: %w", d.ID, err)
		}
		all = append(all, search.Embedded{Document: d, Values: values})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load the vectors: %w", err)
	}
	return all, nil
}

// getSQL is the statement of Get. The + before person_id has SQLite read each vector by its key
// rather than every vector of the person through its index.
const getSQL = "SELECT v.document_id, v.vector FROM vectors v " +
	"WHERE v.document_id IN (SELECT value FROM json_each(?)) AND v.model = ? AND +v.person_id = ?"

func (r *vectors) Get(ctx context.Context, person int64, model string, ids []int64) (map[int64][]float32, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.conn.QueryContext(ctx, getSQL, jsonIDs(ids), model, person)
	if err != nil {
		return nil, fmt.Errorf("read vectors: %w", err)
	}
	defer func() { _ = rows.Close() }()
	vs := make(map[int64][]float32, len(ids))
	for rows.Next() {
		var id int64
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			return nil, fmt.Errorf("read vectors: %w", err)
		}
		values, err := decode(blob)
		if err != nil {
			return nil, fmt.Errorf("read the vector of the document %d: %w", id, err)
		}
		vs[id] = values
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read vectors: %w", err)
	}
	return vs, nil
}

// encode returns the little-endian float32 values of a vector, as the BLOB keeps them.
func encode(values []float32) []byte {
	b := make([]byte, 0, 4*len(values))
	for _, v := range values {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

// decode returns the values of a vector from its BLOB.
func decode(b []byte) ([]float32, error) {
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("a vector of %d bytes holds no whole float32", len(b))
	}
	values := make([]float32, len(b)/4)
	for i := range values {
		values[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return values, nil
}
