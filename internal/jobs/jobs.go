// Package jobs runs the work that waits in the background: the journal of the turns, the ends of
// the sessions, the merges of the facts, the vectors of the documents, the rewrites after a
// forget. Each domain keeps its items in its own tables and says which are ready; the runner runs
// them, tries a failure again later, and sets aside what keeps failing (docs/memory.md).
package jobs

import (
	"context"
	"errors"
)

// ErrLater is wrapped by a Run that failed because what the item needs cannot be reached: the
// model or the embedder. Such a failure is an outage, not a fault of the item: the runner tries
// the item again later without counting it.
var ErrLater = errors.New("JOB_LATER")

// Work is one kind of work in the background, whose items its domain keeps. The runner asks it
// which items are ready and runs them one by one, each by its key, a few at once. It is safe for
// concurrent use.
type Work interface {
	// Name names the work, in lowercase words joined by dots or hyphens ("journal.write",
	// "session.end"): it is how the domain wakes it, and how the runner keeps its attempts across
	// restarts.
	Name() string
	// Due returns the keys of the items ready to run, the oldest first, limit at most, and fewer
	// only when there are no more: the runner reads a shorter list as every item ready. It leaves
	// out the items set aside, whose Attempts in the Ledger are SetAside. A key is an opaque
	// identifier, never what the item holds, and names its item until it is done.
	Due(ctx context.Context, limit int) ([]string, error)
	// Run runs the item key, its calls of a model with the priority of the work (WithPriority). An
	// error is a failure, which the runner tries again later; an error that wraps ErrLater, an
	// outage, which it tries again without counting it. An item already done, or gone, is no
	// failure: Run does nothing and returns nil. Run returns once ctx ends, which the deadline of
	// the work and the stop of the server cancel.
	Run(ctx context.Context, key string) error
}
