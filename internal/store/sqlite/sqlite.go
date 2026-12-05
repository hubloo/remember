// Package sqlite runs the units of work of the server in transactions of its SQLite database, and
// keeps there the one sequence of identifiers.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/store"
)

type transactions struct {
	db *sql.DB
}

// New returns the Store whose units of work are transactions of db.
func New(db *sql.DB) store.Store {
	return &transactions{db: db}
}

// WithTx begins a transaction that takes the write lock at once (_txlock=immediate): the units of
// work that write run one at a time.
func (s *transactions) WithTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return s.run(ctx, nil, fn)
}

// Read begins a deferred transaction, which takes no lock until it reads, and holds it read-only.
func (s *transactions) Read(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return s.run(ctx, &sql.TxOptions{ReadOnly: true}, fn)
}

// run runs fn in a transaction begun with opts, rolled back when fn fails or panics: the deferred
// rollback runs before the panic goes on.
func (s *transactions) run(ctx context.Context, opts *sql.TxOptions, fn func(ctx context.Context, tx store.Tx) error) error {
	if err := store.Outside(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		// SQLite reports a wait whose context ended as a database still locked: the error says why
		// the unit of work gave up.
		if ended := ctx.Err(); ended != nil && !errors.Is(err, ended) {
			err = fmt.Errorf("%w: %w", ended, err)
		}
		return fmt.Errorf("begin a unit of work: %w", err)
	}
	// Once committed, the rollback does nothing.
	defer func() { _ = tx.Rollback() }()
	if err := fn(store.ContextInTx(ctx), &unit{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit a unit of work: %w", err)
	}
	return nil
}

// Bind returns the store.Repository that builds with newRepo the repository R of a unit of work, on
// the Conn of its transaction; R is the interface of the repository in its domain, which newRepo
// returns. The SQLite package of a domain gives it to Fx with fx.Supply, never fx.Provide, which
// would read the function it returns as a constructor:
//
//	fx.Supply(storesqlite.Bind(newEntries))
func Bind[R any](newRepo func(conn Conn) R) store.Repository[R] {
	return func(tx store.Tx) R { return newRepo(newConn(transaction(tx), true)) }
}

// transaction returns the transaction of a unit of work of this package. A unit of work of another
// Store is a mistake in the wiring of the server, which fails at once.
func transaction(tx store.Tx) *sql.Tx {
	u, ok := tx.(*unit)
	if !ok {
		panic(fmt.Sprintf("a SQLite repository bound to a unit of work of another store: %T", tx))
	}
	return u.tx
}

// unit is a unit of work on a transaction.
type unit struct {
	tx *sql.Tx
}

func (u *unit) IDs() store.IDs { return &identifiers{conn: u.tx, inside: true} }
