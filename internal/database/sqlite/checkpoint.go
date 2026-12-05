package sqlite

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/rs/zerolog"
)

const (
	// checkpointEvery is how often the server empties the WAL. secure_delete overwrites what a
	// deletion frees in the pages it writes, but the WAL keeps the images of those pages from before
	// the deletion until it is emptied: what a person forgets lives there at most that long, unless
	// a reader holds the checkpoint back.
	checkpointEvery = 30 * time.Second
	// checkpointWait is how long a checkpoint waits for the locks it needs, together: the write lock
	// a writer holds, then each reader of the WAL to let go. SQLite counts the calls to the busy
	// handler once for the whole checkpoint, and the driver measures the wait from the first of
	// them, so one bound covers every lock. It holds the new writes back while it waits for the
	// readers, so it waits far less than the second past which a unit of work that waits is logged
	// as slow, and one held back gives up and is tried again at the next tick.
	checkpointWait = 200 * time.Millisecond
	// stuckTicks is how many ticks in a row the WAL may stay written before the checkpoints warn,
	// once: five minutes, past which a reader that holds it back is stuck.
	stuckTicks = 10
)

// notEmptied is the message of the log of a checkpoint that did not empty the WAL.
const notEmptied = "WAL not emptied, tried again at the next tick"

// errCheckpointBusy is a checkpoint that could not empty the WAL: a reader of the WAL, a writer or
// another checkpoint held it back past checkpointWait.
var errCheckpointBusy = errors.New("CHECKPOINT_BUSY")

// clock is the time of the checkpoints: the real one, or the one of a test, which moves when the
// test says.
type clock interface {
	// After returns a channel that receives the time once d has passed.
	After(d time.Duration) <-chan time.Time
}

// checkpoints empty the WAL of the database every checkpointEvery, from the start of the server to
// its stop.
type checkpoints struct {
	db    *sql.DB
	wal   string
	clock clock
	// wait is how long a checkpoint waits for the locks it needs, together: checkpointWait.
	wait time.Duration
	log  zerolog.Logger

	// unemptied counts the ticks in a row that left the WAL written, which the loop alone reads
	// and writes.
	unemptied int
	cancel    context.CancelFunc
	// done is closed once the loop has returned.
	done chan struct{}
}

// newCheckpoints returns the checkpoints of db, the database at path, on the time of c, each
// waiting wait for its locks.
func newCheckpoints(db *sql.DB, path string, c clock, wait time.Duration, log zerolog.Logger) *checkpoints {
	return &checkpoints{db: db, wal: path + "-wal", clock: c, wait: wait, log: log, done: make(chan struct{})}
}

// start runs the loop until stop, with a context of its own, which the end of the start of the
// server must not cancel.
func (c *checkpoints) start() {
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	go c.run(ctx)
}

// stop ends the loop, and the waits of the checkpoint running, and waits for it to return until
// ctx ends.
func (c *checkpoints) stop(ctx context.Context) error {
	c.cancel()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop the checkpoints of the database: %w", ctx.Err())
	}
}

// run empties the WAL at each tick of the clock until ctx ends.
func (c *checkpoints) run(ctx context.Context) {
	defer close(c.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.clock.After(checkpointEvery):
		}
		c.checkpoint(ctx)
	}
}

// checkpoint copies the WAL into the database and truncates it, when something was written to it
// since it was last emptied. It never fails the server: a checkpoint that did not empty the WAL
// leaves it written, which the next tick tries again. One held back is logged at debug level, since
// a reader beside the server, the doctor, holds it back as a matter of course; any other failure
// at warn level, and a WAL left written stuckTicks in a row once.
func (c *checkpoints) checkpoint(ctx context.Context) {
	if !c.written() {
		c.unemptied = 0
		return
	}
	err := c.truncate(ctx)
	switch {
	case err == nil:
		c.unemptied = 0
		return
	case ctx.Err() != nil:
		// The stop of the server ended its waits.
		return
	case errors.Is(err, sqlite3.BUSY):
		c.log.Debug().Err(errCheckpointBusy).Msg(notEmptied)
	default:
		c.log.Warn().Err(err).Msg(notEmptied)
	}
	c.unemptied++
	if c.unemptied == stuckTicks {
		c.log.Warn().Int("ticks", c.unemptied).Dur("every", checkpointEvery).
			Msg("WAL not emptied for as many ticks in a row: a reader of it may be stuck")
	}
}

// truncate runs the checkpoint on a connection of its own, whose waits for its locks it bounds by
// c.wait, together, and by ctx, which the stop ends. Nothing bounds the copy into the database and
// its syncs, which run to their end however long they take: stopping them would leave the WAL as
// it was.
func (c *checkpoints) truncate(ctx context.Context) error {
	conn, err := c.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("take a connection: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.Raw(func(dc any) (err error) {
		raw, ok := dc.(driver.Conn)
		if !ok {
			return fmt.Errorf("a connection of another driver: %T", dc)
		}
		db := raw.Raw()
		defer db.SetInterrupt(db.SetInterrupt(ctx))
		if err := db.BusyTimeout(c.wait); err != nil {
			return fmt.Errorf("bound its waits: %w", err)
		}
		defer func() {
			// The pool would give a connection left with the short wait to writes, which would fail
			// past it: one whose wait cannot be given back is closed.
			if restore := db.BusyTimeout(busyTimeout); restore != nil {
				err = sqldriver.ErrBadConn
			}
		}()
		if _, _, err := db.WALCheckpoint("main", sqlite3.CHECKPOINT_TRUNCATE); err != nil {
			return fmt.Errorf("truncate: %w", err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("checkpoint the WAL: %w", err)
	}
	return nil
}

// written tells whether the WAL holds something: a checkpoint that emptied it truncated it, and
// only a write makes it grow again. A WAL whose size cannot be read counts as written.
func (c *checkpoints) written() bool {
	info, err := os.Stat(c.wal)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || info.Size() > 0
}
