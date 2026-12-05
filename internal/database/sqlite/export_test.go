package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

// Clock is the time of the checkpoints, which the tests move.
type Clock = clock

const (
	// CheckpointEvery is how often the server empties the WAL.
	CheckpointEvery = checkpointEvery
	// CheckpointWait is how long a checkpoint waits for the locks it needs, together.
	CheckpointWait = checkpointWait
	// StuckTicks is how many ticks in a row the WAL may stay written before the checkpoints warn.
	StuckTicks = stuckTicks
)

// NewDatabaseOn is NewDatabase on the time of c, each checkpoint waiting wait for its locks.
func NewDatabaseOn(lc fx.Lifecycle, path Path, c Clock, wait time.Duration, log zerolog.Logger) (*sql.DB, error) {
	return newDatabase(lc, path, c, wait, log)
}

// StartCheckpoints starts the checkpoints of db, the database at path, on the time of c, and
// returns their stop.
func StartCheckpoints(db *sql.DB, path string, c Clock, log zerolog.Logger) func(context.Context) error {
	checkpoints := newCheckpoints(db, path, c, checkpointWait, log)
	checkpoints.start()
	return checkpoints.stop
}
