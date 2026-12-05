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
// never gives an identifier twice. Outside a unit of work, it refuses the ctx of one.
type identifiers struct {
	conn   database.Conn
	inside bool
}

func (r *identifiers) Next(ctx context.Context, personID int64, kind store.Kind) (int64, error) {
	if err := r.outside(ctx); err != nil {
		return 0, err
	}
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
	if err := r.outside(ctx); err != nil {
		return "", err
	}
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

// outside refuses the ctx of a unit of work when the identifiers run outside units of work.
func (r *identifiers) outside(ctx context.Context) error {
	if r.inside {
		return nil
	}
	return store.Outside(ctx)
}
