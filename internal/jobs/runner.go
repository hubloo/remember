package jobs

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime/debug"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const (
	// pollEvery is how often the runner asks a work for its items when nothing wakes it: an item
	// that becomes ready with time alone, the end of a silent session, waits for it at most.
	pollEvery = time.Minute
	// firstRetry is how long an item that failed once waits before it runs again; the wait doubles
	// at each failure, up to lastRetry.
	firstRetry = time.Minute
	lastRetry  = time.Hour
	// stopGrace is how long a stop lets the items that run end before it cancels them: within the
	// 15 seconds Fx gives the stop of the server, with time left for the items to return.
	stopGrace = 10 * time.Second
	// setAsideFor is how long an item stays set aside, before the runner forgets its attempts.
	setAsideFor = 30 * 24 * time.Hour
)

// Runner runs the works in the background, from the start of the server to its stop, and tells
// what it set aside.
type Runner interface {
	// SetAside returns the items set aside, of every work, the first set aside first: what the
	// doctor reports.
	SetAside(ctx context.Context) ([]Attempts, error)
}

// clock is the time of the runner: the real one, or the one of a test, which moves when the test
// says.
type clock interface {
	Now() time.Time
	// After returns a channel that receives the time once d has passed.
	After(d time.Duration) <-chan time.Time
}

var (
	// errPanicked is the failure of an item whose run panicked.
	errPanicked = errors.New("JOB_PANICKED")
	// errUnfinished is the failure the runner counts as an item begins to run, and replaces with
	// how the run ended: an item whose run never ended took the server down with it.
	errUnfinished = errors.New("JOB_UNFINISHED")
	// errDeadline is the failure of an item that ran past the deadline of its work.
	errDeadline = errors.New("JOB_DEADLINE")
)

// workName is the form of the name of a work: lowercase words joined by dots or hyphens.
var workName = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*$`)

// runner runs the items of each work, as many at once as the work has workers.
type runner struct {
	lanes  []*lane
	ledger Ledger
	clock  clock
	log    zerolog.Logger

	stopDispatch context.CancelFunc
	cancelRuns   context.CancelFunc
	// done is closed once every lane has stopped and no item runs.
	done chan struct{}
}

// lane is a work and what the runner knows of it, which the dispatcher of the work alone reads and
// writes.
type lane struct {
	work     Work
	name     string
	workers  int
	deadline time.Duration
	wake     <-chan struct{}
	// ended receives the end of each item the lane runs, never more than it has workers.
	ended   chan ended
	running map[string]*inFlight
	// attempts are those of the ledger, read when the lane begins; nil until then.
	attempts map[string]Attempts
	// heldUntil is when the outage that holds the lane may be over; outages counts the outages in
	// a row, which double the hold as failures double the backoff.
	heldUntil time.Time
	outages   int
	// release receives each release of the items held for the credentials of their person, and
	// released returns the people released since it last asked.
	release  <-chan struct{}
	released func() []int64
	// held are the items held for the credentials they run with (Held), which wait apart from
	// their attempts. releases counts the releases of the lane, and lastRelease is the count at the
	// last release of each person: an item of a person released while it ran is not held.
	held        map[string]holding
	releases    int
	lastRelease map[int64]int
}

// holding is how an item is held for the credentials it runs with: until when, how many times in
// a row, which double the hold as failures double the backoff, and the person whose release ends
// it, when the hold names one.
type holding struct {
	until  time.Time
	times  int
	person int64
	named  bool
}

// inFlight is what a lane knows of an item that runs.
type inFlight struct {
	// before are the attempts of the item before its run, which an outage or the stop puts back;
	// failed tells whether it had any.
	before Attempts
	failed bool
	// deadline is when the runner cancels the run with cancel; overdue tells it did.
	deadline time.Time
	cancel   context.CancelCauseFunc
	overdue  bool
	// releases is the count of the releases of the lane as the item began.
	releases int
}

// waiting returns how many items of l wait for their next try, or are held for the credentials
// of their person, those that run aside.
func (l *lane) waiting() int {
	n := 0
	for key, a := range l.attempts {
		if _, running := l.running[key]; !running && !a.SetAside() {
			n++
		}
	}
	for key := range l.held {
		_, running := l.running[key]
		if a, failed := l.attempts[key]; running || failed && !a.SetAside() {
			continue
		}
		n++
	}
	return n
}

// ended is how the run of the item key ended.
type ended struct {
	key string
	err error
}

// newRunner returns the runner of works, which w wakes. It refuses a work without a name of the
// expected form, or with the name of another.
func newRunner(works []registration, w *waker, ledger Ledger, c clock, log zerolog.Logger) (*runner, error) {
	r := &runner{ledger: ledger, clock: c, log: log, done: make(chan struct{})}
	seen := make(map[string]bool, len(works))
	for _, reg := range works {
		if reg.work == nil {
			return nil, errors.New("register a work: the constructor of a work returned none")
		}
		name := reg.work.Name()
		if !workName.MatchString(name) {
			return nil, fmt.Errorf("register the work %q: its name is not lowercase words joined by dots or hyphens", name)
		}
		if seen[name] {
			return nil, fmt.Errorf("register the work %q: two works have its name", name)
		}
		seen[name] = true
		r.lanes = append(r.lanes, &lane{
			work:        reg.work,
			name:        name,
			workers:     reg.workers,
			deadline:    reg.deadline,
			wake:        w.signal(name),
			ended:       make(chan ended, reg.workers),
			running:     make(map[string]*inFlight, reg.workers),
			release:     w.release(name),
			released:    func() []int64 { return w.released(name) },
			held:        map[string]holding{},
			lastRelease: map[int64]int{},
		})
	}
	return r, nil
}

// start runs the dispatcher of each lane until stop. The dispatchers and the items run with
// contexts of their own, which the end of the start of the server must not cancel, and which stop
// cancels one after the other.
func (r *runner) start() {
	dispatch, stopDispatch := context.WithCancel(context.Background())
	runs, cancelRuns := context.WithCancel(context.Background())
	r.stopDispatch, r.cancelRuns = stopDispatch, cancelRuns
	var wg sync.WaitGroup
	for _, l := range r.lanes {
		wg.Go(func() { r.dispatch(dispatch, runs, l) })
	}
	go func() {
		wg.Wait()
		close(r.done)
	}()
}

// stop starts no more item, lets those that run end for stopGrace, then cancels them, and waits
// for them to return until ctx ends. An item cancelled is not counted as a failure: it runs again
// after the restart.
func (r *runner) stop(ctx context.Context) error {
	r.stopDispatch()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
	case <-r.clock.After(stopGrace):
	}
	r.cancelRuns()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop the work in the background: %w", ctx.Err())
	}
}

// dispatch starts the items of l as they are ready, until ctx ends; then it waits for those that
// run. The items run with runs.
func (r *runner) dispatch(ctx, runs context.Context, l *lane) {
	for ctx.Err() == nil {
		wait := r.step(ctx, runs, l)
		select {
		case <-ctx.Done():
		case <-l.wake:
		case <-l.release:
			l.releaseHeld(l.released())
		case e := <-l.ended:
			r.end(runs, l, e)
		case <-r.clock.After(wait):
		}
	}
	for len(l.running) > 0 {
		r.end(runs, l, <-l.ended)
	}
}

// releaseHeld ends the holds of the items of people, whose credentials changed: they run at once.
// The items of the other people stay held.
func (l *lane) releaseHeld(people []int64) {
	l.releases++
	for _, person := range people {
		l.lastRelease[person] = l.releases
	}
	for key, h := range l.held {
		if h.named && l.lastRelease[h.person] == l.releases {
			delete(l.held, key)
		}
	}
}

// step starts the items of l that are ready, as many as l has free workers, cancels those past
// their deadline, and returns how long the dispatcher may wait before it looks at l again.
func (r *runner) step(ctx, runs context.Context, l *lane) time.Duration {
	now := r.clock.Now()
	wait := r.startReady(ctx, runs, l, now)
	return r.cancelOverdue(l, now, wait)
}

// cancelOverdue cancels the items of l that run past their deadline, and returns wait, or how long
// until the next deadline when it comes sooner. The run of an item cancelled ends as a failure.
func (r *runner) cancelOverdue(l *lane, now time.Time, wait time.Duration) time.Duration {
	for key, run := range l.running {
		if run.overdue {
			continue
		}
		if until := run.deadline.Sub(now); until > 0 {
			wait = min(wait, until)
			continue
		}
		run.overdue = true
		run.cancel(errDeadline)
		r.log.Warn().Str("work", l.name).Str("key", key).Dur("deadline", l.deadline).Msg("item past its deadline")
	}
	return wait
}

// startReady starts the items of l that are ready, as many as l has free workers, and returns how
// long the dispatcher may wait before it asks l again.
func (r *runner) startReady(ctx, runs context.Context, l *lane, now time.Time) time.Duration {
	if now.Before(l.heldUntil) {
		return l.heldUntil.Sub(now)
	}
	if l.attempts == nil {
		if err := r.load(ctx, l, now); err != nil {
			if ctx.Err() == nil {
				r.log.Error().Err(err).Str("work", l.name).Msg("read the attempts of a work")
			}
			return pollEvery
		}
	}
	r.release(ctx, l, now)
	free := l.workers - len(l.running)
	if free == 0 {
		// The end of an item wakes the dispatcher.
		return pollEvery
	}
	// The items running or waiting for their next try come first, the oldest: asking for them too
	// leaves room for free items ready. The work leaves out the items set aside, however many.
	limit := free + len(l.running) + l.waiting()
	keys, err := r.due(ctx, l, limit)
	if err != nil {
		if ctx.Err() == nil {
			r.log.Error().Err(err).Str("work", l.name).Msg("ask a work for its items")
		}
		return pollEvery
	}
	if len(keys) < limit {
		r.forgetGone(ctx, l, keys)
	}
	for _, key := range keys {
		if free == 0 {
			return pollEvery
		}
		if r.ready(l, key, now) {
			r.launch(runs, l, key, now)
			free--
		}
	}
	return r.nextTry(l, now)
}

func (r *runner) SetAside(ctx context.Context) ([]Attempts, error) {
	return r.ledger.SetAside(ctx)
}

// load reads the attempts of the items of l, which a restart left. An item whose last run was its
// last try and never ended is set aside: it took the server down with it.
func (r *runner) load(ctx context.Context, l *lane, now time.Time) error {
	listed, err := r.ledger.List(ctx, l.name)
	if err != nil {
		return err
	}
	l.attempts = make(map[string]Attempts, len(listed))
	for _, a := range listed {
		if !a.SetAside() && a.Count >= MaxAttempts {
			a.SetAsideAt = now
			r.keep(ctx, a)
		}
		l.attempts[a.Key] = a
	}
	return nil
}

// release forgets the attempts of the items of l set aside for setAsideFor. The work gives such an
// item again if it still waits, for MaxAttempts more tries, once what it needs is fixed; an item
// gone with its person, which the work no longer gives, leaves nothing in the ledger.
func (r *runner) release(ctx context.Context, l *lane, now time.Time) {
	for key, a := range l.attempts {
		if !a.SetAside() || now.Before(a.SetAsideAt.Add(setAsideFor)) {
			continue
		}
		delete(l.attempts, key)
		r.clear(ctx, l, key)
		r.log.Info().Str("work", l.name).Str("key", key).Msg("item set aside released")
	}
}

// forgetGone forgets the attempts of the items of l that wait for their next try but are no longer
// ready, keys being every item ready: done another way, or gone with their person or a forget. The
// items set aside stay, since a work leaves them out of its items ready, and so do those running.
// It forgets the holds of the items no longer ready as well.
func (r *runner) forgetGone(ctx context.Context, l *lane, keys []string) {
	ready := make(map[string]bool, len(keys))
	for _, key := range keys {
		ready[key] = true
	}
	for key := range l.held {
		if _, running := l.running[key]; !running && !ready[key] {
			delete(l.held, key)
		}
	}
	for key, a := range l.attempts {
		if _, running := l.running[key]; running || ready[key] || a.SetAside() {
			continue
		}
		delete(l.attempts, key)
		r.clear(ctx, l, key)
	}
}

// keep keeps a in the ledger. A ledger that fails is logged, and the runner goes on with what it
// holds in memory, which a restart loses.
func (r *runner) keep(ctx context.Context, a Attempts) {
	if err := r.ledger.Put(ctx, a); err != nil {
		r.log.Error().Err(err).Str("work", a.Work).Str("key", a.Key).Msg("keep the attempts of an item")
	}
}

// clear forgets the attempts of the item key of l in the ledger, logging a ledger that fails.
func (r *runner) clear(ctx context.Context, l *lane, key string) {
	if err := r.ledger.Clear(ctx, l.name, key); err != nil {
		r.log.Error().Err(err).Str("work", l.name).Str("key", key).Msg("clear the attempts of an item")
	}
}

// ready tells whether the item key of l may run now: it does not run already, is not set aside,
// its next try has come, and its hold for the credentials of its person is over.
func (r *runner) ready(l *lane, key string, now time.Time) bool {
	if _, running := l.running[key]; running {
		return false
	}
	if h, held := l.held[key]; held && now.Before(h.until) {
		return false
	}
	a, failed := l.attempts[key]
	return !failed || !a.SetAside() && !now.Before(a.NextAt)
}

// nextTry returns how long until the next try of an item of l that failed or is held,
// pollEvery at most.
func (r *runner) nextTry(l *lane, now time.Time) time.Duration {
	wait := pollEvery
	for key, a := range l.attempts {
		if _, running := l.running[key]; running || a.SetAside() {
			continue
		}
		if until := a.NextAt.Sub(now); until > 0 && until < wait {
			wait = until
		}
	}
	for key, h := range l.held {
		if _, running := l.running[key]; running {
			continue
		}
		if until := h.until.Sub(now); until > 0 && until < wait {
			wait = until
		}
	}
	return wait
}

// launch runs the item key of l with a context of runs, which the deadline of l cancels. It counts
// the run as a failure before it begins, which its end replaces: an item that takes the server
// down with it, a native crash or the memory of the machine run out, is counted all the same, and
// set aside after MaxAttempts restarts rather than taking the server down for good.
func (r *runner) launch(runs context.Context, l *lane, key string, now time.Time) {
	before, failed := l.attempts[key]
	a := before
	a.Work, a.Key = l.name, key
	a.Count++
	a.Error = errUnfinished.Error()
	a.NextAt = now.Add(backoff(a.Count))
	l.attempts[key] = a
	r.keep(context.WithoutCancel(runs), a)
	ctx, cancel := context.WithCancelCause(runs)
	l.running[key] = &inFlight{
		before: before, failed: failed, deadline: now.Add(l.deadline), cancel: cancel, releases: l.releases,
	}
	go func() {
		err := r.run(ctx, l, key)
		if err != nil && errors.Is(context.Cause(ctx), errDeadline) {
			err = errDeadline
		}
		cancel(nil)
		l.ended <- ended{key: key, err: err}
	}()
}

// due asks l for its items ready, and turns a panic into an error, which the dispatcher logs and
// asks again at the next poll: a work must not stop the server, which its supervisor would start
// again into the same panic. The log keeps the stack, never the value of the panic.
func (r *runner) due(ctx context.Context, l *lane, limit int) (keys []string, err error) {
	defer func() {
		if recover() != nil {
			r.log.Error().Str("work", l.name).Bytes("stack", debug.Stack()).Msg("work panicked")
			keys, err = nil, errPanicked
		}
	}()
	return l.work.Due(ctx, limit)
}

// run runs the item key of l, and turns a panic into a failure of the item, so that one item
// cannot stop the server. The log keeps the stack, never the value of the panic, which could hold
// what the item holds.
func (r *runner) run(ctx context.Context, l *lane, key string) (err error) {
	defer func() {
		if recover() != nil {
			r.log.Error().Str("work", l.name).Str("key", key).Bytes("stack", debug.Stack()).Msg("item panicked")
			err = errPanicked
		}
	}()
	return l.work.Run(ctx, key)
}

// end records how the run of an item of l ended, runs being the context it ran with. An item that
// failed once runs was cancelled met the stop, not a fault of its own, and an outage is none
// either, of every item or of the person of the item: each gets back the attempts it had before
// its run. The ledger records the end of an item even once runs is cancelled.
func (r *runner) end(runs context.Context, l *lane, e ended) {
	run := l.running[e.key]
	delete(l.running, e.key)
	ctx := context.WithoutCancel(runs)
	switch {
	case e.err == nil:
		r.succeeded(ctx, l, e.key)
	case runs.Err() != nil:
		r.restore(ctx, l, e.key, run)
	case errors.Is(e.err, ErrHeld):
		r.restore(ctx, l, e.key, run)
		r.holdItem(l, e, run, r.clock.Now())
	case errors.Is(e.err, ErrLater):
		r.restore(ctx, l, e.key, run)
		r.hold(l, e, r.clock.Now())
	default:
		r.failed(ctx, l, e, r.clock.Now())
	}
}

// restore gives the item key of l back the attempts it had before its run, which counted for
// nothing.
func (r *runner) restore(ctx context.Context, l *lane, key string, run *inFlight) {
	if run.failed {
		l.attempts[key] = run.before
		r.keep(ctx, run.before)
		return
	}
	delete(l.attempts, key)
	r.clear(ctx, l, key)
}

// hold stops l from starting items until the outage an item met may be over, without counting it
// against the item: what the work needs cannot be reached, and every item would fail alike. The
// items that met the same outage while l was held change nothing.
func (r *runner) hold(l *lane, e ended, now time.Time) {
	if now.Before(l.heldUntil) {
		return
	}
	l.outages++
	l.heldUntil = now.Add(backoff(l.outages))
	r.log.Warn().Str("work", l.name).Str("key", e.key).Str("error", code(e.err)).Time("until", l.heldUntil).
		Msg("work held by an outage")
}

// holdItem holds the item of e until the credentials it runs with may serve again, without counting
// it against the item nor holding the other items of l: it runs again once a backoff has passed,
// doubled at each hold in a row, or once the credentials of its person change. An item whose person
// was released while it ran met the credentials before: it runs again at once.
func (r *runner) holdItem(l *lane, e ended, run *inFlight, now time.Time) {
	person, named := HeldPerson(e.err)
	if named && l.lastRelease[person] > run.releases {
		return
	}
	h := l.held[e.key]
	h.times++
	h.until = now.Add(backoff(h.times))
	h.person, h.named = person, named
	l.held[e.key] = h
	r.log.Warn().Str("work", l.name).Str("key", e.key).Str("error", code(e.err)).Time("until", h.until).
		Msg("item held by the credentials of its person")
}

// succeeded forgets the attempts of an item that succeeded; the outage that held its work, if
// any, is over.
func (r *runner) succeeded(ctx context.Context, l *lane, key string) {
	l.outages, l.heldUntil = 0, time.Time{}
	delete(l.held, key)
	delete(l.attempts, key)
	r.clear(ctx, l, key)
}

// failed records how the run of an item failed, counted as it began: the item runs again once
// its backoff has passed, or not before its release once it failed MaxAttempts times.
func (r *runner) failed(ctx context.Context, l *lane, e ended, now time.Time) {
	delete(l.held, e.key)
	a := l.attempts[e.key]
	a.Error = code(e.err)
	a.NextAt = now.Add(backoff(a.Count))
	if a.Count >= MaxAttempts {
		a.SetAsideAt = now
	}
	l.attempts[e.key] = a
	r.keep(ctx, a)
	// The code alone: the text of the error could hold what the item holds.
	if a.SetAside() {
		r.log.Error().Str("work", l.name).Str("key", e.key).Str("error", a.Error).Int("attempts", a.Count).
			Msg("item set aside")
		return
	}
	r.log.Warn().Str("work", l.name).Str("key", e.key).Str("error", a.Error).Int("attempts", a.Count).
		Time("next_at", a.NextAt).Msg("item failed")
}

// backoff returns how long an item waits after its n-th failure: firstRetry, doubled at each
// failure, up to lastRetry.
func backoff(n int) time.Duration {
	wait := firstRetry
	for i := 1; i < n && wait < lastRetry; i++ {
		wait *= 2
	}
	return min(wait, lastRetry)
}

// errorCode is the form of the text of a domain error: a stable code in SCREAMING_SNAKE_CASE
// (docs/conventions/go-style.md).
var errorCode = regexp.MustCompile(`^[A-Z][A-Z0-9]*(_[A-Z0-9]+)*$`)

// code returns the code of err: the text of the first error of its chain that is a code, never
// the text around it, which could hold what the item holds. ErrLater and ErrHeld come last, so
// that an outage says what could not be reached. An error of a context is named after it, and an
// error without a code is UNKNOWN.
func code(err error) string {
	if c, ok := firstCode(err); ok {
		return c
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "DEADLINE_EXCEEDED"
	case errors.Is(err, context.Canceled):
		return "CANCELED"
	case errors.Is(err, ErrHeld):
		return ErrHeld.Error()
	case errors.Is(err, ErrLater):
		return ErrLater.Error()
	}
	return "UNKNOWN"
}

// firstCode walks the chain of err, outermost first, for the first error whose text is a code,
// ErrLater and ErrHeld aside.
func firstCode(err error) (string, bool) {
	for err != nil {
		if text := err.Error(); errorCode.MatchString(text) && text != ErrLater.Error() && text != ErrHeld.Error() {
			return text, true
		}
		switch wrapper := err.(type) { //nolint:errorlint // walks the chain errors.Is walks
		case interface{ Unwrap() error }:
			err = wrapper.Unwrap()
		case interface{ Unwrap() []error }:
			for _, inner := range wrapper.Unwrap() {
				if c, ok := firstCode(inner); ok {
					return c, true
				}
			}
			return "", false
		default:
			return "", false
		}
	}
	return "", false
}
