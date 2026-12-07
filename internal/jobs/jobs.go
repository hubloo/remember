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

// ErrHeld is wrapped by a Run that failed because the credentials the item runs with cannot serve
// until someone acts: those its person gave, or the server's own, refused by the provider or out of
// its reach. Such a failure is an outage of the people whose work runs with them alone, not a fault
// of the item: the runner tries the item again later without counting it, goes on with the other
// items of the work, and tries it at once when its person's credentials change (Releaser). Held
// makes such a failure.
var ErrHeld = errors.New("JOB_HELD")

// Held returns err, the failure of an item of person whose credentials cannot serve, as a hold
// (ErrHeld): a release of person runs the item again at once.
func Held(person int64, err error) error {
	if err == nil {
		err = errors.New("no error given")
	}
	return &held{person: person, err: err}
}

// held is the failure Held makes.
type held struct {
	person int64
	err    error
}

func (h *held) Error() string { return ErrHeld.Error() + ": " + h.err.Error() }

func (h *held) Unwrap() []error { return []error{ErrHeld, h.err} }

// HeldPerson returns the person of the item err holds, and false for a hold Held did not make,
// which no release reaches: it waits for its backoff.
func HeldPerson(err error) (int64, bool) {
	h, ok := errors.AsType[*held](err)
	if !ok {
		return 0, false
	}
	return h.person, true
}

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
	// outage, which it tries again without counting it; an error Held made, an outage of the
	// credentials the item runs with alone, which it tries again without counting it nor holding the
	// other items. An item already done, or gone, is no failure: Run does nothing and returns nil. Run returns once ctx ends, which the deadline of
	// the work and the stop of the server cancel.
	Run(ctx context.Context, key string) error
}
