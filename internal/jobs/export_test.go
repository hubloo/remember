package jobs

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/model"
)

// Registration exposes to the tests a work as AsWork registers it.
type Registration = registration

// Work returns the work registered.
func (r registration) Work() Work { return r.work }

// Workers returns how many items of the work the runner runs at once.
func (r registration) Workers() int { return r.workers }

// Deadline returns how long the runner lets an item of the work run.
func (r registration) Deadline() time.Duration { return r.deadline }

// Works is the group of Fx the works join.
const Works = works

// NewWaker returns a Waker whose signals the tests read.
func NewWaker() *waker { return newWaker() }

// Signal returns the signal the runner reads to know the work name was woken.
func (w *waker) Signal(name string) <-chan struct{} { return w.signal(name) }

// Release returns the release the runner of the work name reads.
func (w *waker) Release(name string) <-chan struct{} { return w.release(name) }

// Released returns the people released for the work name since it last asked.
func (w *waker) Released(name string) []int64 { return w.released(name) }

// Register returns the registration of w, as AsWork makes it.
func Register(w Work, opts ...Option) Registration { return register(w, opts) }

// Clock is the time of the runner, which the tests move.
type Clock = clock

// StartRunner starts the runner of works, which reads the time from c, and returns it, the Waker
// of its works, which releases what it holds as well, and how to stop it.
func StartRunner(works []Registration, ledger Ledger, c Clock, log zerolog.Logger) (Runner, Wakers, func(context.Context) error, error) {
	w := newWaker()
	r, err := newRunner(works, w, ledger, c, log)
	if err != nil {
		return nil, nil, nil, err
	}
	r.start()
	return r, w, r.stop, nil
}

// Wakers wakes the works of a runner and releases what it holds.
type Wakers interface {
	Waker
	Releaser
}

const (
	// PollEvery is how often the runner asks a work that nothing wakes.
	PollEvery = pollEvery
	// StopGrace is how long a stop lets the items that run end before it cancels them.
	StopGrace = stopGrace
	// SetAsideFor is how long an item stays set aside.
	SetAsideFor = setAsideFor
)

var (
	// Backoff exposes how long an item waits after its n-th failure.
	Backoff = backoff
	// Code exposes the code the runner keeps of an error.
	Code = code
)

// NewLimiter returns a limiter of size places, which tells waited each call that begins to wait.
func NewLimiter(size int, waited func(Priority)) *limiter {
	l := newLimiter(size)
	l.waited = waited
	return l
}

// Acquire takes a place for a call with the priority of ctx, waiting for one until ctx ends.
func (l *limiter) Acquire(ctx context.Context) error { return l.acquire(ctx, PriorityOf(ctx)) }

// Release gives back the place of a call of priority p.
func (l *limiter) Release(p Priority) { l.release(p) }

// BoundWatched returns Bound(registry, limits), which tells waited each call that begins to wait
// for the model of its role.
func BoundWatched(registry model.Registry, limits Limits, waited func(model.Role, Priority)) model.Registry {
	r, _ := Bound(registry, limits).(*boundRegistry)
	for role, l := range r.calls {
		l.waited = func(p Priority) { waited(role, p) }
	}
	return r
}
