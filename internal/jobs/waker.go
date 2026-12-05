package jobs

import "sync"

// Waker wakes a work, so that the runner asks it for its items at once rather than at its next
// poll: the domain that queued an item calls it once the unit of work that queued it is kept. The
// runner takes it apart from the works, so that a domain can both provide a work and wake it.
type Waker interface {
	// Wake has the runner ask the work name for its items at once. It never blocks: a work woken
	// several times before the runner asks it is asked once, and a name no work has wakes nothing.
	Wake(name string)
}

// waker holds one signal per name of work, made at its first use.
type waker struct {
	mu      sync.Mutex
	signals map[string]chan struct{}
}

func newWaker() *waker {
	return &waker{signals: map[string]chan struct{}{}}
}

func (w *waker) Wake(name string) {
	select {
	case w.signal(name) <- struct{}{}:
	default:
		// Woken already, and not asked yet.
	}
}

// signal returns the signal of the work name, which holds one wake at most.
func (w *waker) signal(name string) chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.signals[name]
	if !ok {
		s = make(chan struct{}, 1)
		w.signals[name] = s
	}
	return s
}
