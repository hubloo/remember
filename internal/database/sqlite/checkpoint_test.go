package sqlite_test

import (
	"bytes"
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// bound is how long a test waits for the checkpoints to do what it waits for: far longer than a
// busy machine takes.
const bound = time.Minute

// marker is the text of the row the tests delete, which must be left in neither file of the
// database.
const marker = "the words of a message the person forgot"

const (
	// notEmptied is the message of the log of a checkpoint that did not empty the WAL.
	notEmptied = "WAL not emptied, tried again at the next tick"
	// stuck ends the message of the log of a WAL left written StuckTicks in a row.
	stuck = "a reader of it may be stuck"
)

// fakeClock is a clock that moves when the test says. It tells the test each wait the checkpoints
// begin: they begin one once done with the tick before.
type fakeClock struct {
	waits chan time.Duration
	ticks chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{waits: make(chan time.Duration, 1), ticks: make(chan time.Time)}
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.waits <- d
	return c.ticks
}

// idle waits until the checkpoints begin their next wait, which lasts CheckpointEvery.
func (c *fakeClock) idle(t *testing.T) {
	t.Helper()
	select {
	case d := <-c.waits:
		require.Equal(t, sqlite.CheckpointEvery, d)
	case <-time.After(bound):
		require.FailNow(t, "the checkpoints began no wait")
	}
}

// tick ends the wait of the checkpoints, and waits until they begin the next one, done with the
// tick.
func (c *fakeClock) tick(t *testing.T) {
	t.Helper()
	select {
	case c.ticks <- time.Now():
	case <-time.After(bound):
		require.FailNow(t, "the checkpoints wait for no tick")
	}
	c.idle(t)
}

// startDatabase starts the database at path until the test ends, on the time of clock, each
// checkpoint waiting wait for its locks, logging to logs, and waits until its checkpoints begin
// their first wait.
func startDatabase(t *testing.T, path string, clock *fakeClock, wait time.Duration, logs *bytes.Buffer) *sql.DB {
	t.Helper()
	lc := fxtest.NewLifecycle(t)
	db, err := sqlite.NewDatabaseOn(lc, sqlite.Path(path), clock, wait, zerolog.New(logs))
	require.NoError(t, err)
	lc.RequireStart()
	t.Cleanup(lc.RequireStop)
	clock.idle(t)
	return db
}

// write writes a row holding the marker into db.
func write(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), "CREATE TABLE kept (text TEXT)")
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), "INSERT INTO kept (text) VALUES (?)", marker)
	require.NoError(t, err)
}

// statements is the repository of the tests: the statements of the unit of work they run in.
var statements = storesqlite.Bind(func(conn storesqlite.Conn) storesqlite.Conn { return conn })

// forget deletes the row holding the marker from db, in a unit of work, as the server forgets.
func forget(t *testing.T, db *sql.DB) {
	t.Helper()
	err := storesqlite.New(db, zerolog.Nop()).WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		_, err := statements(tx).ExecContext(ctx, "DELETE FROM kept WHERE text = ?", marker)
		return err
	})
	require.NoError(t, err)
}

// readSnapshot opens the database at path to read it beside the server, as the doctor does, and
// reads in a transaction, whose snapshot it holds until the test calls the function it returns.
func readSnapshot(t *testing.T, path string) func() {
	t.Helper()
	reader, err := sqlite.OpenReadOnly(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })
	snapshot, err := reader.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	t.Cleanup(func() { _ = snapshot.Rollback() })
	var rows int
	require.NoError(t, snapshot.QueryRowContext(t.Context(), "SELECT count(*) FROM kept").Scan(&rows))
	return func() { require.NoError(t, snapshot.Rollback()) }
}

// holds tells whether the file at path holds the marker.
func holds(t *testing.T, path string) bool {
	t.Helper()
	file, err := os.ReadFile(filepath.Clean(path))
	require.NoError(t, err)
	return bytes.Contains(file, []byte(marker))
}

func TestTheCheckpointsLeaveNothingOfADeletedRowInTheFilesOfTheDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	clock := newFakeClock()
	var logs bytes.Buffer
	db := startDatabase(t, path, clock, sqlite.CheckpointWait, &logs)
	write(t, db)
	forget(t, db)
	require.True(t, holds(t, path+"-wal"), "the WAL holds the row from before its deletion")

	clock.tick(t)

	assert.False(t, holds(t, path), "the database")
	assert.False(t, holds(t, path+"-wal"), "the WAL")
	assert.NotContains(t, logs.String(), notEmptied)
}

func TestACheckpointLongerThanItsWaitForALockEmptiesTheWAL(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	clock := newFakeClock()
	var logs bytes.Buffer
	// The wait bounds the waits for the locks alone, which no one holds here: not the copy, nor the
	// syncs, which take longer than a nanosecond.
	db := startDatabase(t, path, clock, time.Nanosecond, &logs)
	write(t, db)
	forget(t, db)

	clock.tick(t)

	assert.False(t, holds(t, path+"-wal"))
	assert.NotContains(t, logs.String(), notEmptied)
}

func TestACheckpointAReaderHoldsBackIsTriedAgainAtTheNextTick(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	clock := newFakeClock()
	var logs bytes.Buffer
	db := startDatabase(t, path, clock, time.Millisecond, &logs)
	write(t, db)
	release := readSnapshot(t, path)
	forget(t, db)

	clock.tick(t)

	assert.True(t, holds(t, path+"-wal"), "the WAL the reader holds")
	assert.Contains(t, logs.String(), `{"level":"debug","error":"CHECKPOINT_BUSY","message":"`+notEmptied+`"}`)
	assert.NotContains(t, logs.String(), marker)
	_, err := db.ExecContext(t.Context(), "INSERT INTO kept (text) VALUES ('later')")
	require.NoError(t, err, "the writes go on")
	release()

	clock.tick(t)

	assert.False(t, holds(t, path), "the database")
	assert.False(t, holds(t, path+"-wal"), "the WAL")
}

func TestACheckpointGivesItsConnectionBackWithTheWaitOfTheWrites(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	clock := newFakeClock()
	var logs bytes.Buffer
	db := startDatabase(t, path, clock, time.Millisecond, &logs)
	// One connection: the one each checkpoint takes is the one the writes take after it.
	db.SetMaxOpenConns(1)
	write(t, db)
	release := readSnapshot(t, path)
	forget(t, db)

	clock.tick(t)
	require.Contains(t, logs.String(), notEmptied, "a checkpoint held back")
	release()
	clock.tick(t)
	require.False(t, holds(t, path+"-wal"), "a checkpoint that emptied the WAL")

	assert.Equal(t, "60000", pragma(t, db, "busy_timeout"))
}

func TestTheCheckpointsWarnOnceOfAWALAReaderKeepsWritten(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	clock := newFakeClock()
	var logs bytes.Buffer
	db := startDatabase(t, path, clock, time.Millisecond, &logs)
	write(t, db)
	release := readSnapshot(t, path)
	forget(t, db)
	for range sqlite.StuckTicks - 1 {
		clock.tick(t)
	}
	require.NotContains(t, logs.String(), stuck)

	clock.tick(t)
	clock.tick(t)

	assert.Equal(t, 1, strings.Count(logs.String(), stuck))
	assert.Contains(t, logs.String(), `{"level":"warn","ticks":10,"every":30000,"message":"WAL not emptied for as many ticks in a row: `+stuck+`"}`)
	release()
	clock.tick(t)
	assert.False(t, holds(t, path+"-wal"), "the WAL the reader let go")
	// A new streak warns again.
	_, err := db.ExecContext(t.Context(), "INSERT INTO kept (text) VALUES (?)", marker)
	require.NoError(t, err)
	release = readSnapshot(t, path)
	forget(t, db)
	for range sqlite.StuckTicks {
		clock.tick(t)
	}
	release()
	assert.Equal(t, 2, strings.Count(logs.String(), stuck))
}

func TestACheckpointRunsOnlyOnAWALWrittenSinceTheLastOne(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	clock := newFakeClock()
	var logs bytes.Buffer
	db := startDatabase(t, path, clock, sqlite.CheckpointWait, &logs)
	// A checkpoint tried on a closed database fails, which the log tells: one left untried does not.
	require.NoError(t, db.Close())
	_, err := os.Stat(path + "-wal")
	require.ErrorIs(t, err, fs.ErrNotExist, "the last connection removes the WAL")

	clock.tick(t)
	require.NoError(t, os.WriteFile(path+"-wal", nil, 0o600))
	clock.tick(t)

	assert.NotContains(t, logs.String(), notEmptied, "no WAL, then an empty one")
	require.NoError(t, os.WriteFile(path+"-wal", []byte("written"), 0o600))

	clock.tick(t)

	assert.Contains(t, logs.String(), `{"level":"warn","error":"take a connection: sql: database is closed","message":"`+notEmptied+`"}`)
}

// heldClock is a clock whose first wait never begins until the test lets it: the loop of the
// checkpoints holds there, and only the end of its context ends its stop.
type heldClock struct {
	entered, release chan struct{}
}

func (c *heldClock) After(time.Duration) <-chan time.Time {
	close(c.entered)
	<-c.release
	return nil
}

func TestTheStopOfTheCheckpointsGivesUpWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "remember.db")
	clock := &heldClock{entered: make(chan struct{}), release: make(chan struct{})}
	stop := sqlite.StartCheckpoints(open(t, path), path, clock, zerolog.Nop())
	select {
	case <-clock.entered:
	case <-time.After(bound):
		require.FailNow(t, "the checkpoints began no wait")
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	stopped := make(chan error, 1)
	go func() { stopped <- stop(ended) }()

	select {
	case err := <-stopped:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(bound):
		require.FailNow(t, "the stop waited past the end of its context")
	}
	close(clock.release)
	require.NoError(t, stop(t.Context()), "the loop returns once its wait ends")
}
