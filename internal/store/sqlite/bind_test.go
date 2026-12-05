package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/store/sqlite"
)

var errFailure = errors.New("failure")

// Notes is the repository of a domain of the tests, which keeps notes.
type Notes interface {
	// Add adds a note of the person and returns the identifier it took.
	Add(ctx context.Context, personID int64) (int64, error)
	// Count returns how many notes the person has.
	Count(ctx context.Context, personID int64) (int, error)
}

// notes is the SQLite repository of the notes, as the SQLite package of a domain writes it.
type notes struct {
	conn sqlite.Conn
}

func newNotes(conn sqlite.Conn) Notes { return &notes{conn: conn} }

func (n *notes) Add(ctx context.Context, personID int64) (int64, error) {
	if err := n.conn.Outside(ctx); err != nil {
		return 0, err
	}
	id, err := n.conn.IDs.Next(ctx, personID, store.KindFact)
	if err != nil {
		return 0, err
	}
	_, err = n.conn.ExecContext(ctx, "INSERT INTO notes (person_id, id) VALUES (?, ?)", personID, id)
	return id, err
}

func (n *notes) Count(ctx context.Context, personID int64) (int, error) {
	if err := n.conn.Outside(ctx); err != nil {
		return 0, err
	}
	var count int
	err := n.conn.QueryRowContext(ctx, "SELECT count(*) FROM notes WHERE person_id = ?", personID).Scan(&count)
	return count, err
}

const notesSchema = "CREATE TABLE notes (person_id INTEGER NOT NULL REFERENCES people (id), id INTEGER NOT NULL) STRICT"

// openNotes returns a database with the table of the notes, the store of its units of work, and a
// person.
func openNotes(t *testing.T, schema string) (*sql.DB, store.Store, int64) {
	t.Helper()
	db := sqlitetest.Open(t)
	_, err := db.ExecContext(t.Context(), schema)
	require.NoError(t, err)
	return db, sqlite.New(db, zerolog.Nop()), sqlitetest.AddPerson(t, db, "owner")
}

// kindOf returns the kind of the record id names among those of personID in s.
func kindOf(t *testing.T, s store.Store, personID, id int64) (store.Kind, error) {
	t.Helper()
	var kind store.Kind
	var err error
	require.NoError(t, s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		kind, err = tx.IDs().Kind(ctx, personID, id)
		return nil
	}))
	return kind, err
}

func TestARepositoryBoundToAUnitOfWorkTakesItsIdentifiersAndWritesInItsTransaction(t *testing.T) {
	db, s, owner := openNotes(t, notesSchema)
	bound := sqlite.Bind(newNotes)
	add := func(fail bool) (int64, error) {
		var id int64
		return id, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			if id, err = bound(tx).Add(ctx, owner); err != nil {
				return err
			}
			count, err := bound(tx).Count(ctx, owner)
			require.NoError(t, err)
			assert.Positive(t, count, "the unit of work sees its own writes")
			if fail {
				return errFailure
			}
			return nil
		})
	}

	_, err := add(true)
	require.ErrorIs(t, err, errFailure)
	kept, err := add(false)
	require.NoError(t, err)

	count, err := newNotes(sqlite.NewConn(db)).Count(t.Context(), owner)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "the note of the unit of work undone is undone with it")
	kind, err := kindOf(t, s, owner, kept)
	require.NoError(t, err)
	assert.Equal(t, store.KindFact, kind)
}

func TestARepositoryOutsideUnitsOfWorkRefusesTheContextOfOne(t *testing.T) {
	db, s, owner := openNotes(t, notesSchema)
	conn := sqlite.NewConn(db)
	outside := newNotes(conn)
	added, err := outside.Add(t.Context(), owner)
	require.NoError(t, err)

	err = s.WithTx(t.Context(), func(ctx context.Context, _ store.Tx) error {
		_, err := outside.Add(ctx, owner)
		require.ErrorIs(t, err, store.ErrNested)
		_, err = outside.Count(ctx, owner)
		require.ErrorIs(t, err, store.ErrNested)
		_, err = conn.IDs.Next(ctx, owner, store.KindFact)
		require.ErrorIs(t, err, store.ErrNested)
		_, err = conn.IDs.Kind(ctx, owner, added)
		require.ErrorIs(t, err, store.ErrNested)
		return nil
	})

	require.NoError(t, err)
	count, err := outside.Count(t.Context(), owner)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	kind, err := conn.IDs.Kind(t.Context(), owner, added)
	require.NoError(t, err)
	assert.Equal(t, store.KindFact, kind)
}

func TestAUnitOfWorkThatCannotCommitKeepsNothing(t *testing.T) {
	// The identifier of a note is checked when the unit of work commits.
	db, s, owner := openNotes(t, `CREATE TABLE parents (id INTEGER PRIMARY KEY) STRICT;
		CREATE TABLE notes (person_id INTEGER NOT NULL,
			id INTEGER NOT NULL REFERENCES parents (id) DEFERRABLE INITIALLY DEFERRED) STRICT`)
	bound := sqlite.Bind(newNotes)
	var id int64

	err := s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		id, err = bound(tx).Add(ctx, owner)
		return err
	})

	require.ErrorContains(t, err, "commit a unit of work")
	count, err := newNotes(sqlite.NewConn(db)).Count(t.Context(), owner)
	require.NoError(t, err)
	assert.Zero(t, count)
	_, err = kindOf(t, s, owner, id)
	require.ErrorIs(t, err, store.ErrIDNotFound)
}

func TestARepositoryRunsWhatFollowsItsWritesOnceTheyAreKept(t *testing.T) {
	db, s, owner := openNotes(t, notesSchema)
	bound := sqlite.Bind(func(conn sqlite.Conn) sqlite.Conn { return conn })
	outside := newNotes(sqlite.NewConn(db))
	var seen []int
	// seeing records how many notes the person has once kept, read outside the unit of work.
	seeing := func() {
		count, err := outside.Count(t.Context(), owner)
		require.NoError(t, err)
		seen = append(seen, count)
	}
	write := func(fail bool) error {
		return s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			conn := bound(tx)
			if _, err := newNotes(conn).Add(ctx, owner); err != nil {
				return err
			}
			conn.Kept(seeing)
			conn.Kept(func() { seen = append(seen, -1) })
			assert.Empty(t, seen, "nothing runs before the unit of work is kept")
			if fail {
				return errFailure
			}
			return nil
		})
	}

	require.ErrorIs(t, write(true), errFailure)
	assert.Empty(t, seen, "nothing runs for a unit of work undone")
	require.NoError(t, write(false))
	assert.Equal(t, []int{1, -1}, seen, "each runs once kept, in the order asked for")

	seen = nil
	sqlite.NewConn(db).Kept(seeing)
	assert.Equal(t, []int{1}, seen, "outside units of work, at once")
}

func TestAUnitOfWorkThatCannotCommitRunsNothingThatFollowsIt(t *testing.T) {
	_, s, owner := openNotes(t, `CREATE TABLE parents (id INTEGER PRIMARY KEY) STRICT;
		CREATE TABLE notes (person_id INTEGER NOT NULL,
			id INTEGER NOT NULL REFERENCES parents (id) DEFERRABLE INITIALLY DEFERRED) STRICT`)
	bound := sqlite.Bind(func(conn sqlite.Conn) sqlite.Conn { return conn })
	ran := false

	err := s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		conn := bound(tx)
		conn.Kept(func() { ran = true })
		_, err := newNotes(conn).Add(ctx, owner)
		return err
	})

	require.ErrorContains(t, err, "commit a unit of work")
	assert.False(t, ran)
}

// foreignTx is a unit of work of another Store.
type foreignTx struct{}

func (foreignTx) IDs() store.IDs { return nil }

func TestARepositoryCannotBeBoundToAUnitOfWorkOfAnotherStore(t *testing.T) {
	bound := sqlite.Bind(newNotes)

	assert.PanicsWithValue(t, "a SQLite repository bound to a unit of work of another store: sqlite_test.foreignTx",
		func() { bound(foreignTx{}) })
}
