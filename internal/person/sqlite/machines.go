package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/hubloo/remember/internal/person"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// machineColumns are the columns scanMachine reads, in its order.
const machineColumns = "id, person_id, name, public_key, created_at, last_seen_at"

// machines keeps the machines in the table machines, a removed one with its removed_at.
type machines struct {
	conn storesqlite.Conn
}

func newMachines(conn storesqlite.Conn) person.MachineRepository {
	return &machines{conn: conn}
}

func (r *machines) Add(ctx context.Context, personID int64, name string, publicKey []byte, joinedAt time.Time) (person.Machine, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return person.Machine{}, err
	}
	// The server's own machine has NULL, which the partial index keeps to one row: an empty BLOB
	// would be a key like any other.
	var key any
	if len(publicKey) > 0 {
		key = publicKey
	}
	var id int64
	err := r.conn.QueryRowContext(ctx,
		"INSERT INTO machines (person_id, name, public_key, created_at) VALUES (?, ?, ?, ?) RETURNING id",
		personID, name, key, nanos(joinedAt)).Scan(&id)
	switch {
	case errors.Is(err, sqlite3.CONSTRAINT_UNIQUE):
		return person.Machine{}, person.ErrKeyRegistered
	case errors.Is(err, sqlite3.CONSTRAINT_FOREIGNKEY):
		return person.Machine{}, person.ErrPersonNotFound
	case err != nil:
		return person.Machine{}, fmt.Errorf("register a machine: %w", err)
	}
	m := person.Machine{ID: id, PersonID: personID, Name: name, JoinedAt: timeOf(nanos(joinedAt))}
	if key != nil {
		m.PublicKey = append([]byte(nil), publicKey...)
	}
	return m, nil
}

func (r *machines) Get(ctx context.Context, id int64) (person.Machine, error) {
	return r.one(ctx, "WHERE id = ? AND removed_at IS NULL", id)
}

func (r *machines) ByKey(ctx context.Context, publicKey []byte) (person.Machine, error) {
	if len(publicKey) == 0 {
		return person.Machine{}, person.ErrMachineNotFound
	}
	return r.one(ctx, "WHERE public_key = ? AND removed_at IS NULL", publicKey)
}

func (r *machines) Own(ctx context.Context) (person.Machine, error) {
	return r.one(ctx, "WHERE public_key IS NULL AND removed_at IS NULL")
}

func (r *machines) OfPerson(ctx context.Context, personID int64) ([]person.Machine, error) {
	return r.all(ctx, "list the machines of a person", "WHERE person_id = ? AND removed_at IS NULL", personID)
}

func (r *machines) List(ctx context.Context) ([]person.Machine, error) {
	return r.all(ctx, "list the machines", "WHERE removed_at IS NULL")
}

// all returns the machines where finds with args, in the order they joined; what says what it
// lists.
func (r *machines) all(ctx context.Context, what, where string, args ...any) ([]person.Machine, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, "SELECT "+machineColumns+" FROM machines "+where+" ORDER BY id", args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return collect(rows, scanMachine, what)
}

func (r *machines) Remove(ctx context.Context, id int64, removedAt time.Time) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	res, err := r.conn.ExecContext(ctx, "UPDATE machines SET removed_at = ? WHERE id = ? AND removed_at IS NULL",
		nanos(removedAt), id)
	if err != nil {
		return fmt.Errorf("remove a machine: %w", err)
	}
	removed, err := affected(res)
	if err != nil {
		return fmt.Errorf("remove a machine: %w", err)
	}
	if !removed {
		return person.ErrMachineNotFound
	}
	return nil
}

func (r *machines) MarkSeen(ctx context.Context, personID, id int64, seenAt time.Time) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	// MAX keeps the later of the two times, and still counts the row of the machine as changed,
	// which tells it apart from a machine the person does not have.
	res, err := r.conn.ExecContext(ctx, `UPDATE machines SET last_seen_at = MAX(IFNULL(last_seen_at, ?), ?)
		WHERE id = ? AND person_id = ? AND removed_at IS NULL`, nanos(seenAt), nanos(seenAt), id, personID)
	if err != nil {
		return fmt.Errorf("mark a machine seen: %w", err)
	}
	marked, err := affected(res)
	if err != nil {
		return fmt.Errorf("mark a machine seen: %w", err)
	}
	if !marked {
		return person.ErrMachineNotFound
	}
	return nil
}

// one returns the one machine where finds with args, or ErrMachineNotFound.
func (r *machines) one(ctx context.Context, where string, args ...any) (person.Machine, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return person.Machine{}, err
	}
	m, err := scanMachine(r.conn.QueryRowContext(ctx, "SELECT "+machineColumns+" FROM machines "+where, args...).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return person.Machine{}, person.ErrMachineNotFound
	}
	if err != nil {
		return person.Machine{}, fmt.Errorf("find a machine: %w", err)
	}
	return m, nil
}

// scanMachine reads a machine from machineColumns, with the Scan of a row.
func scanMachine(scan func(dest ...any) error) (person.Machine, error) {
	var m person.Machine
	var joinedAt int64
	var lastSeenAt sql.NullInt64
	if err := scan(&m.ID, &m.PersonID, &m.Name, &m.PublicKey, &joinedAt, &lastSeenAt); err != nil {
		return person.Machine{}, err //nolint:wrapcheck // its callers say what they read
	}
	m.JoinedAt = timeOf(joinedAt)
	if lastSeenAt.Valid {
		m.LastSeenAt = timeOf(lastSeenAt.Int64)
	}
	return m, nil
}
