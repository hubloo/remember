package sqlite

import (
	"database/sql"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/search"
)

// NewIndexWithClock is NewIndex on the time now tells.
func NewIndexWithClock(db *sql.DB, log zerolog.Logger, now func() time.Time) search.Index {
	return newIndex(db, log, now)
}
