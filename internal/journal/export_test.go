package journal

import (
	"time"
)

// WithClock returns j, a Journal of NewJournal, reading the time from now.
func WithClock(j Journal, now func() time.Time) Journal {
	j.(*journal).now = now
	return j
}
