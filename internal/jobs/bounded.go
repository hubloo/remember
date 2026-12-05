package jobs

import (
	"context"
	"fmt"
	"sync"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/model"
)

// Limits are how many calls of the model of each role run at once.
type Limits struct {
	// Fast bounds the calls of the fast model.
	Fast int
	// Strong bounds the calls of the strong model.
	Strong int
}

// DefaultLimits are the bounds of the server: three calls of each model at once.
var DefaultLimits = Limits{Fast: 3, Strong: 3}

// BoundModels gives every module the models of the roles bounded by DefaultLimits (Bound). The
// server puts it at the root of its modules: a decoration reaches the module that holds it and
// those under it alone.
var BoundModels = fx.Decorate(func(r model.Registry) model.Registry { return Bound(r, DefaultLimits) })

// Bound returns registry, whose model of each role runs at most as many calls at once as limits
// says, a limit below one taking its default. The other calls wait, the greatest priority of their
// context first (WithPriority), then in the order they came; a call whose context ends while it
// waits leaves the queue.
func Bound(registry model.Registry, limits Limits) model.Registry {
	size := func(limit, fallback int) int {
		if limit < 1 {
			return fallback
		}
		return limit
	}
	return &boundRegistry{registry: registry, calls: map[model.Role]*limiter{
		model.Fast:   newLimiter(size(limits.Fast, DefaultLimits.Fast)),
		model.Strong: newLimiter(size(limits.Strong, DefaultLimits.Strong)),
	}}
}

// boundRegistry gives the models of registry, each bounded by the limiter of its role, which
// every model of the role shares.
type boundRegistry struct {
	registry model.Registry
	calls    map[model.Role]*limiter
}

func (r *boundRegistry) Model(role model.Role) (model.Model, error) {
	m, err := r.registry.Model(role)
	if err != nil {
		return nil, err
	}
	calls, ok := r.calls[role]
	if !ok {
		return m, nil
	}
	return &bounded{model: m, calls: calls}, nil
}

// bounded is a model whose calls wait for a place in calls.
type bounded struct {
	model model.Model
	calls *limiter
}

// Complete sends a request the model can send once a place is free, and refuses the others at
// once, so that they hold no place.
func (b *bounded) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	if err := req.Validate(); err != nil {
		return model.Response{}, err
	}
	if err := b.calls.acquire(ctx); err != nil {
		return model.Response{}, err
	}
	defer b.calls.release()
	return b.model.Complete(ctx, req)
}

// limiter lets a number of calls run at once; the others wait, the greatest priority first, then
// in the order they came. A place frees only when a call ends and no call waits: while one waits,
// the place passes to it.
type limiter struct {
	mu   sync.Mutex
	free int
	// waiting are the calls that wait, in the order they came.
	waiting []*waiter
	// waited, when set, is told each call that begins to wait: the tests read it.
	waited func(Priority)
}

// waiter is a call that waits for a place, which it holds once turn is closed.
type waiter struct {
	priority Priority
	turn     chan struct{}
}

func newLimiter(size int) *limiter {
	return &limiter{free: size}
}

// acquire takes a place, waiting for one until ctx ends.
func (l *limiter) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("wait for a call of the model: %w", err)
	}
	l.mu.Lock()
	if l.free > 0 {
		l.free--
		l.mu.Unlock()
		return nil
	}
	w := &waiter{priority: PriorityOf(ctx), turn: make(chan struct{})}
	l.waiting = append(l.waiting, w)
	l.mu.Unlock()
	if l.waited != nil {
		l.waited(w.priority)
	}
	select {
	case <-w.turn:
		return nil
	case <-ctx.Done():
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-w.turn:
		// The place came as the call gave up: it passes on.
		l.handOver()
	default:
		for i, other := range l.waiting {
			if other == w {
				l.waiting = append(l.waiting[:i], l.waiting[i+1:]...)
				break
			}
		}
	}
	return fmt.Errorf("wait for a call of the model: %w", ctx.Err())
}

// release gives back the place of a call that ended.
func (l *limiter) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.handOver()
}

// handOver gives a place to the call that waits with the greatest priority, the first that came
// among equals, or frees it when none waits. l.mu is held.
func (l *limiter) handOver() {
	if len(l.waiting) == 0 {
		l.free++
		return
	}
	first := 0
	for i, w := range l.waiting {
		if w.priority > l.waiting[first].priority {
			first = i
		}
	}
	w := l.waiting[first]
	l.waiting = append(l.waiting[:first], l.waiting[first+1:]...)
	close(w.turn)
}
