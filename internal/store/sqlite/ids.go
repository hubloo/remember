// Package sqlite runs the units of work of the server in transactions of its SQLite database, and
// keeps there the one sequence of identifiers.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/store"
)

// identifiers keeps the sequence of identifiers in the table identifiers, whose AUTOINCREMENT
// never gives an identifier twice.
type identifiers struct {
	conn database.Conn
}

func (r *identifiers) Next(ctx context.Context, personID int64, kind store.Kind) (int64, error) {
	if !kind.Known() {
		return 0, fmt.Errorf("give an identifier to a record of kind %q: %w", kind, store.ErrUnknownKind)
	}
	var id int64
	if err := r.conn.QueryRowContext(ctx, "INSERT INTO identifiers (person_id, kind) VALUES (?, ?) RETURNING id",
		personID, string(kind)).Scan(&id); err != nil {
		return 0, fmt.Errorf("give an identifier: %w", err)
	}
	return id, nil
}

func (r *identifiers) Kind(ctx context.Context, personID, id int64) (store.Kind, error) {
	var kind string
	err := r.conn.QueryRowContext(ctx, "SELECT kind FROM identifiers WHERE id = ? AND person_id = ?",
		id, personID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", store.ErrIDNotFound
	}
	if err != nil {
		return "", fmt.Errorf("find the kind of an identifier: %w", err)
	}
	return store.Kind(kind), nil
}
