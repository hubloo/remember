package sqlite

import (
	"database/sql"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/store"
)

// NewWithClock returns the Store of New, which reads the time from now.
func NewWithClock(db *sql.DB, log zerolog.Logger, now func() time.Time) store.Store {
	return &transactions{db: db, log: log, now: now}
}
