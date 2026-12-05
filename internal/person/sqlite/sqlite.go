// Package sqlite keeps the people of the server, their machines and what the server knows of the
// pairing codes in its SQLite database.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// Repositories returns the repositories of the people bound to the units of work of s, a SQLite
// store, as Module gives them to Fx: for the tests of what runs on them.
func Repositories(s store.Store) person.Repositories {
	return person.Repositories{
		Store:    s,
		People:   storesqlite.Bind(newPeople),
		Machines: storesqlite.Bind(newMachines),
		Codes:    storesqlite.Bind(newCodes),
	}
}

// nanos is t as the table keeps it: Unix nanoseconds, in UTC.
func nanos(t time.Time) int64 {
	return t.UnixNano()
}

// timeOf is the time the table keeps as n Unix nanoseconds.
func timeOf(n int64) time.Time {
	return time.Unix(0, n).UTC()
}

// people keeps the people in the table people.
type people struct {
	conn storesqlite.Conn
}

func newPeople(conn storesqlite.Conn) person.PersonRepository {
	return &people{conn: conn}
}

func (r *people) Add(ctx context.Context, name string, createdAt time.Time) (person.Person, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return person.Person{}, err
	}
	var id int64
	err := r.conn.QueryRowContext(ctx, "INSERT INTO people (name, created_at) VALUES (?, ?) RETURNING id",
		name, nanos(createdAt)).Scan(&id)
	if errors.Is(err, sqlite3.CONSTRAINT_UNIQUE) {
		return person.Person{}, person.ErrNameTaken
	}
	if err != nil {
		return person.Person{}, fmt.Errorf("add a person: %w", err)
	}
	return person.Person{ID: id, Name: name, CreatedAt: timeOf(nanos(createdAt))}, nil
}

func (r *people) Get(ctx context.Context, id int64) (person.Person, error) {
	return r.one(ctx, "SELECT id, name, created_at FROM people WHERE id = ?", id)
}

func (r *people) ByName(ctx context.Context, name string) (person.Person, error) {
	return r.one(ctx, "SELECT id, name, created_at FROM people WHERE name = ?", name)
}

func (r *people) List(ctx context.Context) ([]person.Person, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, "SELECT id, name, created_at FROM people ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list the people: %w", err)
	}
	return collect(rows, scanPerson, "list the people")
}

// one returns the one person query finds with args, or ErrPersonNotFound.
func (r *people) one(ctx context.Context, query string, args ...any) (person.Person, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return person.Person{}, err
	}
	p, err := scanPerson(r.conn.QueryRowContext(ctx, query, args...).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return person.Person{}, person.ErrPersonNotFound
	}
	if err != nil {
		return person.Person{}, fmt.Errorf("find a person: %w", err)
	}
	return p, nil
}

// scanPerson reads a person from the columns id, name and created_at, with the Scan of a row.
func scanPerson(scan func(dest ...any) error) (person.Person, error) {
	var p person.Person
	var createdAt int64
	if err := scan(&p.ID, &p.Name, &createdAt); err != nil {
		return person.Person{}, err //nolint:wrapcheck // its callers say what they read
	}
	p.CreatedAt = timeOf(createdAt)
	return p, nil
}

// collect reads every row of rows with read, and closes them; what says what failed.
func collect[T any](rows *sql.Rows, read func(scan func(dest ...any) error) (T, error), what string) ([]T, error) {
	defer func() { _ = rows.Close() }()
	var all []T
	for rows.Next() {
		item, err := read(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		all = append(all, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return all, nil
}

// affected returns whether res changed a row.
func affected(res sql.Result) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return false, err //nolint:wrapcheck // its callers say what they changed
	}
	return n > 0, nil
}
