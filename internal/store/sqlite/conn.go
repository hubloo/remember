package sqlite

import (
	"context"
	"database/sql"

	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/store"
)

// Conn is what the SQLite repository of a domain runs on: its statements, on the database outside
// units of work or on the transaction of one, and the sequence of identifiers on the same, from
// which the repository takes the identifier of each new record.
type Conn struct {
	database.Conn
	// IDs gives the identifiers of the new records, in the transaction of the statements.
	IDs    store.IDs
	inside bool
}

// NewConn returns the Conn of the repositories outside units of work: their statements run on db,
// each in a transaction of its own.
func NewConn(db *sql.DB) Conn {
	return newConn(db, false)
}

// newConn returns the Conn of statements run on conn, inside a unit of work or not.
func newConn(conn database.Conn, inside bool) Conn {
	return Conn{Conn: conn, IDs: &identifiers{conn: conn, inside: inside}, inside: inside}
}

// Outside returns store.ErrNested when the repository runs outside units of work and ctx is the
// ctx of one, whose transaction its statements would wait for; inside a unit of work, nil. A
// repository calls it before its statements.
func (c Conn) Outside(ctx context.Context) error {
	if c.inside {
		return nil
	}
	return store.Outside(ctx)
}
