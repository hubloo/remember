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
	IDs store.IDs
	// unit is the unit of work of the statements; nil outside units of work.
	unit *unit
}

// NewConn returns the Conn of the repositories outside units of work: their statements run on db,
// each in a transaction of its own.
func NewConn(db *sql.DB) Conn {
	return Conn{Conn: db, IDs: &identifiers{conn: db}}
}

// newConn returns the Conn of the statements of the unit of work u.
func newConn(u *unit) Conn {
	return Conn{Conn: u.tx, IDs: &identifiers{conn: u.tx, inside: true}, unit: u}
}

// Outside returns store.ErrNested when the repository runs outside units of work and ctx is the
// ctx of one, whose transaction its statements would wait for; inside a unit of work, nil. A
// repository calls it before its statements.
func (c Conn) Outside(ctx context.Context) error {
	if c.unit != nil {
		return nil
	}
	return store.Outside(ctx)
}

// Kept runs fn once the statements run so far are kept: once the unit of work they run in
// commits, and never when it is undone; outside units of work, where each statement is kept as it
// ends, at once. A repository calls it with what must follow its writes and never see them
// undone, as waking the work in the background that reads them. fn runs after the unit of work,
// in the goroutine that asked for it, and must not block.
func (c Conn) Kept(fn func()) {
	if c.unit == nil {
		fn()
		return
	}
	c.unit.onKept(fn)
}
