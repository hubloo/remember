package jobs

import (
	"context"
	"time"
)

// MaxAttempts is how many failures of an item set it aside: the runner no longer runs it, and the
// doctor reports it, for 30 days.
const MaxAttempts = 5

// Attempts are the runs of an item that did not succeed, the one under way among them, which the
// runner keeps until the item succeeds.
type Attempts struct {
	// Work is the name of the work of the item.
	Work string
	// Key is the key of the item, as its work gives it.
	Key string
	// Count is how many runs of the item failed or never ended, the outages aside.
	Count int
	// Error is the code of the last error, never its text, which could hold what the item holds.
	Error string
	// NextAt is when the runner may run the item again.
	NextAt time.Time
	// SetAsideAt is when the item was set aside, after MaxAttempts failures; zero until then.
	SetAsideAt time.Time
}

// SetAside tells whether the item was set aside.
func (a Attempts) SetAside() bool {
	return !a.SetAsideAt.IsZero()
}

// Ledger keeps the Attempts of the items whose last run failed or has not ended, so that a restart
// of the server picks up where the runner was. It holds no person and nothing of what an item holds: the key of
// each item and the code of its last error.
type Ledger interface {
	// List returns the Attempts of the items of work, in the order of their keys.
	List(ctx context.Context, work string) ([]Attempts, error)
	// Put keeps a, in place of the Attempts kept for its item.
	Put(ctx context.Context, a Attempts) error
	// Clear forgets the Attempts of the item key of work; an item without any is no error.
	Clear(ctx context.Context, work, key string) error
	// SetAside returns the Attempts of the items set aside, of every work, the first set aside
	// first.
	SetAside(ctx context.Context) ([]Attempts, error)
}
