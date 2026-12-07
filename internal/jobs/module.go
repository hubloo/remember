package jobs

import (
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

// Module runs the works the domains register with AsWork, from the start of the server to its
// stop, and provides the Waker that wakes them, the Releaser that releases what it holds for the
// credentials of a person, and the Runner the doctor reads. The server wires the Ledger of its
// database (jobs/sqlite).
var Module = fx.Module("jobs",
	fx.Provide(fx.Private, newWaker),
	fx.Provide(func(w *waker) Waker { return w }, func(w *waker) Releaser { return w }),
	fx.Provide(fx.Annotate(newStartedRunner, fx.ParamTags(``, works))),
	// The runner starts with the server even when nothing reads it.
	fx.Invoke(func(Runner) {}),
)

// newStartedRunner returns the Runner of works, which starts with the server and stops with it,
// on the time of the machine.
func newStartedRunner(lc fx.Lifecycle, works []registration, w *waker, ledger Ledger, log zerolog.Logger) (Runner, error) {
	r, err := newRunner(works, w, ledger, realClock{}, log)
	if err != nil {
		return nil, err
	}
	lc.Append(fx.StartStopHook(r.start, r.stop))
	return r, nil
}

// realClock is the time of the machine.
type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
