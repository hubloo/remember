package jobs

// Registration exposes to the tests a work as AsWork registers it.
type Registration = registration

// Work returns the work registered.
func (r registration) Work() Work { return r.work }

// Workers returns how many items of the work the runner runs at once.
func (r registration) Workers() int { return r.workers }

// Works is the group of Fx the works join.
const Works = works

// NewWaker returns a Waker whose signals the tests read.
func NewWaker() *waker { return newWaker() }

// Signal returns the signal the runner reads to know the work name was woken.
func (w *waker) Signal(name string) <-chan struct{} { return w.signal(name) }
