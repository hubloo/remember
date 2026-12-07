package sqlite_test

import (
	"bytes"
	"context"
	"database/sql"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/credential/credentialtest"
	"github.com/hubloo/remember/internal/credential/sqlite"
	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	jobsmocks "github.com/hubloo/remember/internal/jobs/mocks"
	"github.com/hubloo/remember/internal/secret"
)

func TestContract(t *testing.T) {
	credentialtest.RunRepository(t, func(t *testing.T) credentialtest.Subject {
		db := sqlitetest.Open(t)
		ada := sqlitetest.AddPerson(t, db, "ada")
		removed := addMachine(t, db, ada, "lost laptop")
		removeMachine(t, db, removed)
		return credentialtest.Subject{
			Repository: sqlite.NewRepository(db),
			People:     [2]int64{ada, sqlitetest.AddPerson(t, db, "grace")},
			Removed:    removed,
		}
	})
}

func TestRemovingAPersonRemovesTheirCredentials(t *testing.T) {
	db := sqlitetest.Open(t)
	person := sqlitetest.AddPerson(t, db, "ada")
	r := sqlite.NewRepository(db)
	require.NoError(t, r.Put(t.Context(), person, credential.Row{
		Agent: credential.ClaudeCode, Sealed: []byte("sealed"), SetAt: time.Unix(1_800_000_000, 0).UTC(),
	}))

	_, err := db.ExecContext(t.Context(), "DELETE FROM people WHERE id = ?", person)
	require.NoError(t, err)

	var left int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM person_credentials").Scan(&left))
	assert.Zero(t, left)
}

func TestRemovingAMachineRemovesTheCredentialsItGaveAlone(t *testing.T) {
	db := sqlitetest.Open(t)
	ada := sqlitetest.AddPerson(t, db, "ada")
	laptop, desktop := addMachine(t, db, ada, "laptop"), addMachine(t, db, ada, "desktop")
	grace := sqlitetest.AddPerson(t, db, "grace")
	r := sqlite.NewRepository(db)
	at := time.Unix(1_800_000_000, 0).UTC()
	fromLaptop := credential.Row{Agent: credential.ClaudeCode, Machine: laptop, Sealed: []byte("sealed-1"), SetAt: at}
	fromDesktop := credential.Row{Agent: "codex", Machine: desktop, Sealed: []byte("sealed-2"), SetAt: at}
	require.NoError(t, r.Put(t.Context(), ada, fromLaptop))
	require.NoError(t, r.Put(t.Context(), ada, fromDesktop))
	require.NoError(t, r.Put(t.Context(), grace, credential.Row{Agent: credential.ClaudeCode, Machine: desktop + 1, Sealed: []byte("sealed-3"), SetAt: at}))

	_, err := db.ExecContext(t.Context(), "UPDATE machines SET name = 'old laptop' WHERE id = ?", laptop)
	require.NoError(t, err)
	rows, err := r.List(t.Context(), ada)
	require.NoError(t, err)
	assert.Len(t, rows, 2, "a machine changed but not removed keeps them")

	removeMachine(t, db, laptop)

	rows, err = r.List(t.Context(), ada)
	require.NoError(t, err)
	assert.Equal(t, []credential.Row{fromDesktop}, rows)
	theirs, err := r.List(t.Context(), grace)
	require.NoError(t, err)
	assert.Len(t, theirs, 1)
}

// addMachine adds a machine named name for person to db, and returns its id.
func addMachine(t *testing.T, db *sql.DB, person int64, name string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRowContext(t.Context(),
		"INSERT INTO machines (person_id, name, public_key, created_at) VALUES (?, ?, ?, 0) RETURNING id",
		person, name, []byte("key of "+name)).Scan(&id))
	return id
}

// removeMachine removes the machine id of db, as the directory of the people does.
func removeMachine(t *testing.T, db *sql.DB, id int64) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), "UPDATE machines SET removed_at = 1 WHERE id = ?", id)
	require.NoError(t, err)
}

func TestCredentialsGivenWhileTheirMachineIsRemovedAreNotKept(t *testing.T) {
	db := sqlitetest.Open(t)
	ada := sqlitetest.AddPerson(t, db, "ada")
	laptop := addMachine(t, db, ada, "laptop")
	gateway := netip.MustParseAddr("203.0.113.10")
	resolved := 0
	// The machine is removed while the server resolves the host of the base URL it gave, once the
	// first credentials it gave are kept.
	resolver := resolverFunc(func(context.Context, string) ([]netip.Addr, error) {
		if resolved++; resolved == 2 {
			removeMachine(t, db, laptop)
		}
		return []netip.Addr{gateway}, nil
	})
	releaser := jobsmocks.NewReleaser(t)
	releaser.EXPECT().ReleaseHeld(ada).Once()
	keeper := credential.NewKeeper(sqlite.NewRepository(db), plainSealer{}, releaser, resolver)
	given := credential.Credentials{Key: "sk-ant-api03-first", BaseURL: "https://gateway.example.com"}
	changed, err := keeper.Set(t.Context(), ada, laptop, credential.ClaudeCode, given)
	require.NoError(t, err)
	require.True(t, changed)

	given.Key = "sk-ant-api03-second"
	_, err = keeper.Set(t.Context(), ada, laptop, credential.ClaudeCode, given)

	require.ErrorIs(t, err, credential.ErrMachineRemoved)
	assert.NotContains(t, err.Error(), given.Key)
	var left int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM person_credentials").Scan(&left))
	assert.Zero(t, left, "neither the credentials it gave before nor those it gave as it was removed")
}

// resolverFunc resolves with a function.
type resolverFunc func(ctx context.Context, host string) ([]netip.Addr, error)

func (f resolverFunc) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	return f(ctx, host)
}

// plainSealer seals nothing, its seal the additional data then the plaintext: enough for a test that
// never reads the key back.
type plainSealer struct{}

func (plainSealer) Seal(_ context.Context, plaintext, additionalData []byte) ([]byte, error) {
	return append(append([]byte{}, additionalData...), plaintext...), nil
}

func (plainSealer) Open(_ context.Context, sealed, additionalData []byte) ([]byte, error) {
	plaintext, ok := bytes.CutPrefix(sealed, additionalData)
	if !ok {
		return nil, secret.ErrUnsealable
	}
	return append([]byte{}, plaintext...), nil
}

func TestATriggerRefusesToMoveCredentialsToAMachineRemoved(t *testing.T) {
	db := sqlitetest.Open(t)
	ada := sqlitetest.AddPerson(t, db, "ada")
	laptop, lost := addMachine(t, db, ada, "laptop"), addMachine(t, db, ada, "lost laptop")
	removeMachine(t, db, lost)
	require.NoError(t, sqlite.NewRepository(db).Put(t.Context(), ada, credential.Row{
		Agent: credential.ClaudeCode, Machine: laptop, Sealed: []byte("sealed"), SetAt: time.Unix(1_800_000_000, 0).UTC(),
	}))

	_, err := db.ExecContext(t.Context(), "UPDATE person_credentials SET machine_id = ?", lost)

	require.ErrorContains(t, err, "MACHINE_REMOVED")
}

func TestTheTableRefusesFailuresWithoutTheirTimeOrReason(t *testing.T) {
	db := sqlitetest.Open(t)
	person := sqlitetest.AddPerson(t, db, "ada")

	for _, values := range []string{"NULL, NULL, 1", "1, NULL, 1", "NULL, 'REFUSED', 1", "1, 'REFUSED', 0"} {
		_, err := db.ExecContext(t.Context(), "INSERT INTO person_credentials "+
			"(person_id, agent, machine_id, sealed, set_at, failed_at, failure, failures) "+
			"VALUES (?, 'claude-code', 1, x'00', 0, "+values+")", person)

		require.Error(t, err, values)
	}
}

func TestTheRepositoryFailsOnAClosedDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	r := sqlite.NewRepository(db)
	require.NoError(t, db.Close())
	at := time.Unix(1_800_000_000, 0).UTC()

	_, _, getErr := r.Get(t.Context(), 1, credential.ClaudeCode)
	_, listErr := r.List(t.Context(), 1)
	putErr := r.Put(t.Context(), 1, credential.Row{Agent: credential.ClaudeCode, Sealed: []byte("sealed"), SetAt: at})
	_, deleteErr := r.Delete(t.Context(), 1, credential.ClaudeCode)
	_, failErr := r.Fail(t.Context(), 1, credential.ClaudeCode, []byte("sealed"), credential.FailureRefused, at, at)
	_, clearErr := r.Clear(t.Context(), 1, credential.ClaudeCode, []byte("sealed"))

	require.ErrorContains(t, getErr, "read the credentials")
	require.ErrorContains(t, listErr, "list the credentials")
	require.ErrorContains(t, putErr, "keep the credentials")
	require.ErrorContains(t, deleteErr, "forget the credentials")
	require.ErrorContains(t, failErr, "record a failure of the credentials")
	require.ErrorContains(t, clearErr, "forget the failures of the credentials")
}

func TestTheRepositoryFailsOnARowItCannotRead(t *testing.T) {
	db := sqlitetest.Open(t)
	// STRICT keeps a text out of an INTEGER column: a table without it stands for a row the build
	// cannot read.
	_, err := db.ExecContext(t.Context(), "DROP TABLE person_credentials; CREATE TABLE person_credentials "+
		"(person_id INTEGER, agent TEXT, machine_id INTEGER, sealed BLOB, set_at, failed_at INTEGER, failure TEXT, "+
		"failures INTEGER); INSERT INTO person_credentials VALUES (1, 'claude-code', 1, x'00', 'yesterday', NULL, NULL, 0)")
	require.NoError(t, err)

	_, err = sqlite.NewRepository(db).List(t.Context(), 1)

	require.ErrorContains(t, err, "list the credentials")
}
