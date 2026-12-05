package person_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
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

// publicURL is the address of the server of the tests.
const publicURL = "https://memory.example.com:7444"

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

// counter is randomness that is not: each byte it gives is the next of a count, so that a test
// knows the identifier and the secret of each code.
type counter struct {
	mu   sync.Mutex
	next byte
}

func (c *counter) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range p {
		p[i] = c.next
		c.next++
	}
	return len(p), nil
}

// failingReader gives no randomness.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errFailure }

// limitedReader gives n random bytes, then fails.
type limitedReader struct {
	n int
}

func (r *limitedReader) Read(p []byte) (int, error) {
	if r.n == 0 {
		return 0, errFailure
	}
	n := min(len(p), r.n)
	r.n -= n
	return n, nil
}

// serverKey is the key of a server of the tests.
type serverKey struct {
	der []byte
	err error
}

func (k serverKey) PublicKey(context.Context) ([]byte, error) { return k.der, k.err }

// logs is the log of the people of a test, which joins in parallel write at once.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// String returns what the log holds.
func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// Reset forgets what the log holds.
func (l *logs) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf.Reset()
}

// fixture is the people of a test, kept in a database of its own.
type fixture struct {
	people person.People
	db     *sql.DB
	clock  *clock
	logs   *logs
	// server is the public key of the server, which its codes pin in mtls.
	server []byte
}

// newFixture returns the people of a server in mtls, whose owner is the account ada and whose
// machine is named server, as tune leaves its options; the owner is not made yet.
func newFixture(t *testing.T, tune ...func(*person.Options)) *fixture {
	t.Helper()
	db := sqlitetest.Open(t)
	f := &fixture{db: db, clock: &clock{now: start}, logs: &logs{}, server: newKey(t)}
	opts := person.Options{
		Owner:     person.Owner{Name: "ada", Machine: "server"},
		Network:   config.Network{Mode: config.NetworkMTLS, Address: ":7444", PublicURL: publicURL},
		ServerKey: serverKey{der: f.server},
		Now:       f.clock.Now,
		Random:    &counter{},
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

// newKey returns the public key of a new P-256 key, the DER of its SubjectPublicKeyInfo.
func newKey(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return der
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

// newMocked returns the people of a server in mtls on mocks of the repositories.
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
		Owner:     person.Owner{Name: "ada", Machine: "server"},
		Network:   config.Network{Mode: config.NetworkMTLS, Address: ":7444", PublicURL: publicURL},
		ServerKey: serverKey{der: newKey(t)},
		Now:       func() time.Time { return start },
		Random:    &counter{},
	}, zerolog.Nop())
	return m
}
