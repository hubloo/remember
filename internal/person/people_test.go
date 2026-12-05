package person_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/person/mocks"
	personsqlite "github.com/hubloo/remember/internal/person/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var errFailure = errors.New("failure")

// start is when the clock of a test starts.
var start = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

// clock is the clock of a test, which moves when the test says.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock by d.
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fixture is the people of a test, kept in a database of its own.
type fixture struct {
	people person.People
	db     *sql.DB
	clock  *clock
	logs   *bytes.Buffer
}

// newFixture returns the people of a server whose owner is the account ada and whose machine is
// named server, as tune leaves its options; the owner is not made yet.
func newFixture(t *testing.T, tune ...func(*person.Options)) *fixture {
	t.Helper()
	db := sqlitetest.Open(t)
	f := &fixture{db: db, clock: &clock{now: start}, logs: &bytes.Buffer{}}
	opts := person.Options{
		Owner: person.Owner{Name: "ada", Machine: "server"},
		Now:   f.clock.Now,
	}
	for _, change := range tune {
		change(&opts)
	}
	f.people = person.New(f.repositories(), opts, zerolog.New(f.logs))
	return f
}

// count returns what query counts with args in the database of f.
func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.db.QueryRowContext(t.Context(), query, args...).Scan(&n))
	return n
}

// repositories returns the repositories of the database of f, on a store of their own.
func (f *fixture) repositories() person.Repositories {
	return personsqlite.Repositories(storesqlite.New(f.db, zerolog.Nop()))
}

// withOwner returns the fixture once its owner is made.
func withOwner(t *testing.T, f *fixture) *fixture {
	t.Helper()
	require.NoError(t, f.people.EnsureOwner(t.Context()))
	return f
}

// fakeStore runs every unit of work on no transaction: the repositories of the tests that use it
// are mocks, which need none.
type fakeStore struct{}

func (fakeStore) WithTx(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	return fn(store.ContextInTx(ctx), nil)
}

func (fakeStore) Read(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	return fn(store.ContextInTx(ctx), nil)
}

// mocked is the people of a test on mocks of the repositories, for the failures a database never
// gives on demand.
type mocked struct {
	people   person.People
	persons  *mocks.PersonRepository
	machines *mocks.MachineRepository
	codes    *mocks.CodeRepository
}

// newMocked returns the people of a server on mocks of the repositories.
func newMocked(t *testing.T) *mocked {
	t.Helper()
	m := &mocked{
		persons:  mocks.NewPersonRepository(t),
		machines: mocks.NewMachineRepository(t),
		codes:    mocks.NewCodeRepository(t),
	}
	repos := person.Repositories{
		Store:    fakeStore{},
		People:   func(store.Tx) person.PersonRepository { return m.persons },
		Machines: func(store.Tx) person.MachineRepository { return m.machines },
		Codes:    func(store.Tx) person.CodeRepository { return m.codes },
	}
	m.people = person.New(repos, person.Options{
		Owner: person.Owner{Name: "ada", Machine: "server"},
		Now:   func() time.Time { return start },
	}, zerolog.Nop())
	return m
}
