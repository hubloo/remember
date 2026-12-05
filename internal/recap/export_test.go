package recap

import (
	"time"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/store"
)

// NewWithClock returns the Builder of NewBuilder, which reads the time, and its time zone, from now.
func NewWithClock(s store.Store, facts store.Repository[knowledge.Facts], threads store.Repository[session.Threads], machines Machines, now func() time.Time) Builder {
	return newBuilder(s, facts, threads, machines, now)
}
