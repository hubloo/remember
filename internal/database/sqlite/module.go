package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/database/migrations"
)

// Module provides the database of the server, opened and migrated when the server starts, its WAL
// emptied on a short period while it runs, and closed when it stops. The server supplies the Path
// of the database.
var Module = fx.Module("database.sqlite",
	fx.Provide(NewDatabase),
	// Opening the database at start, even before a repository needs it, fails a broken migration
	// at once rather than on the first request.
	fx.Invoke(func(*sql.DB) {}),
)

// Path is the file of the database: server/remember.db in the home folder (config.md), which the
// configuration gives.
type Path string

// NewDatabase returns the database at path. It opens when the server starts, which applies the
// migrations the database lacks, has its WAL emptied on a short period while the server runs, and
// closes when the server stops.
func NewDatabase(lc fx.Lifecycle, path Path, log zerolog.Logger) (*sql.DB, error) {
	return newDatabase(lc, path, realClock{}, checkpointWait, log)
}

// newDatabase is NewDatabase on the time of c, each checkpoint waiting wait for its locks.
func newDatabase(lc fx.Lifecycle, path Path, c clock, wait time.Duration, log zerolog.Logger) (*sql.DB, error) {
	db, err := connect(string(path))
	if err != nil {
		return nil, err
	}
	start := func(ctx context.Context) error {
		if err := prepare(string(path)); err != nil {
			return err
		}
		if err := db.PingContext(ctx); err != nil {
			return fmt.Errorf("open the database: %w", err)
		}
		applied, err := Migrate(ctx, db, migrations.SQLite)
		if err != nil {
			return err
		}
		if len(applied) > 0 {
			log.Info().Strs("migrations", applied).Msg("database migrated")
		}
		return nil
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			err := start(ctx)
			if err != nil {
				// Fx stops only the hooks that started.
				_ = db.Close()
			}
			return err
		},
		OnStop: func(context.Context) error {
			if err := db.Close(); err != nil {
				return fmt.Errorf("close the database: %w", err)
			}
			return nil
		},
	})
	// Appended after the hook of the database, the checkpoints start once it is migrated and stop
	// before it closes.
	checkpoints := newCheckpoints(db, string(path), c, wait, log)
	lc.Append(fx.StartStopHook(checkpoints.start, checkpoints.stop))
	return db, nil
}

// realClock is the time of the machine.
type realClock struct{}

func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
