// Package sqlite runs the units of work of the server in transactions of its SQLite database, and
// keeps there the one sequence of identifiers.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/store"
)

// slowUnit is how long a unit of work that writes may hold the write lock, or wait for it, before
// it is logged: every other write waits for it, and one that waits past the busy timeout fails.
const slowUnit = time.Second

type transactions struct {
	db  *sql.DB
	log zerolog.Logger
	now func() time.Time
}

// New returns the Store whose units of work are transactions of db. It logs to log the units of
// work that hold the writes back.
func New(db *sql.DB, log zerolog.Logger) store.Store {
	return &transactions{db: db, log: log, now: time.Now}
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
	asked := s.now()
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		// SQLite reports a wait whose context ended as a database still locked: the error says why
		// the unit of work gave up.
		if ended := ctx.Err(); ended != nil && !errors.Is(err, ended) {
			err = fmt.Errorf("%w: %w", ended, err)
		}
		// A unit of work that waited in vain is a write lost: the log names it with its wait.
		s.measure(opts, s.now().Sub(asked), 0, err)
		return fmt.Errorf("begin a unit of work: %w", err)
	}
	begun := s.now()
	// Deferred first, so that it runs last and counts the rollback of a unit of work undone.
	defer func() { s.measure(opts, begun.Sub(asked), s.now().Sub(begun), nil) }()
	// Once committed, the rollback does nothing.
	defer func() { _ = tx.Rollback() }()
	u := &unit{tx: tx}
	if err := fn(store.ContextInTx(ctx), u); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit a unit of work: %w", err)
	}
	u.commit()
	return nil
}

// measure logs a unit of work that writes and held the write lock past slowUnit, which held the
// other writes back, or waited for it past slowUnit, held back by another one; a unit of work that
// only reads takes no lock. It names the functions that ran the unit of work, which the log alone
// would not tell apart, and nothing of what the unit of work wrote.
func (s *transactions) measure(opts *sql.TxOptions, waited, held time.Duration, failed error) {
	if opts != nil && opts.ReadOnly || waited < slowUnit && held < slowUnit {
		return
	}
	s.log.Warn().Err(failed).Str("unit", caller()).Dur("held", held).Dur("waited", waited).Msg("slow unit of work")
}

// callerFrames is how many functions caller names, from the one that asked for the unit of work.
const callerFrames = 4

const (
	// modulePath prefixes the name of every function of the server.
	modulePath = "github.com/hubloo/remember/"
	// thisPackage prefixes the functions of this package, which ask for no unit of work of their
	// own.
	thisPackage = modulePath + "internal/store/sqlite."
)

// caller returns the functions that asked for the running unit of work, innermost first, outside
// this package and the runtime, with the path of the module left out.
func caller() string {
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	var names []string
	for len(names) < callerFrames {
		frame, more := frames.Next()
		name := frame.Function
		if name != "" && !strings.HasPrefix(name, thisPackage) && !strings.HasPrefix(name, "runtime.") {
			names = append(names, strings.TrimPrefix(name, modulePath))
		}
		if !more {
			break
		}
	}
	return strings.Join(names, " < ")
}

// Bind returns the store.Repository that builds with newRepo the repository R of a unit of work, on
// the Conn of its transaction; R is the interface of the repository in its domain, which newRepo
// returns. The SQLite package of a domain gives it to Fx with fx.Supply, never fx.Provide, which
// would read the function it returns as a constructor:
//
//	fx.Supply(storesqlite.Bind(newEntries))
func Bind[R any](newRepo func(conn Conn) R) store.Repository[R] {
	return func(tx store.Tx) R { return newRepo(newConn(unitOf(tx))) }
}

// unitOf returns tx, a unit of work of this package. A unit of work of another Store is a mistake
// in the wiring of the server, which fails at once.
func unitOf(tx store.Tx) *unit {
	u, ok := tx.(*unit)
	if !ok {
		panic(fmt.Sprintf("a SQLite repository bound to a unit of work of another store: %T", tx))
	}
	return u
}

// unit is a unit of work on a transaction, and what runs once it is kept (Conn.Kept).
type unit struct {
	tx *sql.Tx

	mu   sync.Mutex
	kept []func()
}

func (u *unit) IDs() store.IDs { return &identifiers{conn: u.tx, inside: true} }

// onKept has fn run once u is kept.
func (u *unit) onKept(fn func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.kept = append(u.kept, fn)
}

// commit runs what runs once u is kept, in the order it was asked for.
func (u *unit) commit() {
	u.mu.Lock()
	kept := u.kept
	u.kept = nil
	u.mu.Unlock()
	for _, fn := range kept {
		fn()
	}
}
