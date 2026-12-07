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

// Releaser releases the items the runner holds for the credentials of their person (Held): the
// domain that changes the credentials of a person calls it once they are kept.
type Releaser interface {
	// ReleaseHeld has the runner run at once the items of person it holds for their credentials,
	// of every work, and an item of person that runs as it is called again at once should it meet
	// the credentials it ran with. The items of the other people stay held. It never blocks.
	ReleaseHeld(person int64)
}

// waker holds one signal per name of work, and one release per name with the people it releases,
// each made at its first use.
type waker struct {
	mu       sync.Mutex
	signals  map[string]chan struct{}
	releases map[string]*release
}

// release is what the waker tells the runner of one work: that people were released, and who.
type release struct {
	signal chan struct{}
	people map[int64]bool
}

func newWaker() *waker {
	return &waker{signals: map[string]chan struct{}{}, releases: map[string]*release{}}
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

func (w *waker) ReleaseHeld(person int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range w.releases {
		r.people[person] = true
		select {
		case r.signal <- struct{}{}:
		default:
			// Released already, and not read yet: the people wait with it.
		}
	}
}

// releaseOf returns the release of the work name, made at its first use.
func (w *waker) releaseOf(name string) *release {
	r, ok := w.releases[name]
	if !ok {
		r = &release{signal: make(chan struct{}, 1), people: map[int64]bool{}}
		w.releases[name] = r
	}
	return r
}

// release returns the signal of the releases of the work name, which holds one at most: the
// runner then takes the people released with released.
func (w *waker) release(name string) chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.releaseOf(name).signal
}

// released returns the people released for the work name since it last asked, and forgets them.
func (w *waker) released(name string) []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := w.releaseOf(name)
	people := make([]int64, 0, len(r.people))
	for person := range r.people {
		people = append(people, person)
	}
	clear(r.people)
	return people
}
