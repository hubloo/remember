package jobs_test

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/jobs/jobstest"
	"github.com/hubloo/remember/internal/store"
)

// bound is how long a test waits for a signal of the runner: a busy machine never reaches it.
const bound = 10 * time.Second

// fakeLedger is a Ledger held in memory, which fails every call while fail is set.
type fakeLedger struct {
	mu       sync.Mutex
	attempts map[[2]string]jobs.Attempts
	fail     error
}

var _ jobs.Ledger = (*fakeLedger)(nil)

func newFakeLedger(seed ...jobs.Attempts) *fakeLedger {
	l := &fakeLedger{attempts: map[[2]string]jobs.Attempts{}}
	for _, a := range seed {
		l.attempts[[2]string{a.Work, a.Key}] = a
	}
	return l
}

func TestFakeLedgerPassesTheContract(t *testing.T) {
	jobstest.RunLedger(t, func(*testing.T) jobs.Ledger { return newFakeLedger() })
}

// failWith has every call fail with err from now on, or none for nil.
func (l *fakeLedger) failWith(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fail = err
}

// enter locks the ledger for a call, or returns why the call fails, the ledger unlocked.
func (l *fakeLedger) enter(ctx context.Context) error {
	if err := store.Outside(ctx); err != nil {
		return err
	}
	l.mu.Lock()
	if l.fail != nil {
		l.mu.Unlock()
		return l.fail
	}
	return nil
}

func (l *fakeLedger) List(ctx context.Context, work string) ([]jobs.Attempts, error) {
	if err := l.enter(ctx); err != nil {
		return nil, err
	}
	defer l.mu.Unlock()
	return l.sorted(func(a jobs.Attempts) bool { return a.Work == work }, func(a, b jobs.Attempts) int {
		return cmp.Compare(a.Key, b.Key)
	}), nil
}

func (l *fakeLedger) Put(ctx context.Context, a jobs.Attempts) error {
	if err := l.enter(ctx); err != nil {
		return err
	}
	defer l.mu.Unlock()
	l.attempts[[2]string{a.Work, a.Key}] = a
	return nil
}

func (l *fakeLedger) Clear(ctx context.Context, work, key string) error {
	if err := l.enter(ctx); err != nil {
		return err
	}
	defer l.mu.Unlock()
	delete(l.attempts, [2]string{work, key})
	return nil
}

func (l *fakeLedger) SetAside(ctx context.Context) ([]jobs.Attempts, error) {
	if err := l.enter(ctx); err != nil {
		return nil, err
	}
	defer l.mu.Unlock()
	return l.sorted(jobs.Attempts.SetAside, func(a, b jobs.Attempts) int {
		return cmp.Or(a.SetAsideAt.Compare(b.SetAsideAt), cmp.Compare(a.Work, b.Work), cmp.Compare(a.Key, b.Key))
	}), nil
}

// all returns every attempts the ledger holds, in the order of their works and keys.
func (l *fakeLedger) all() []jobs.Attempts {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sorted(func(jobs.Attempts) bool { return true }, func(a, b jobs.Attempts) int {
		return cmp.Or(cmp.Compare(a.Work, b.Work), cmp.Compare(a.Key, b.Key))
	})
}

func (l *fakeLedger) sorted(keep func(jobs.Attempts) bool, order func(a, b jobs.Attempts) int) []jobs.Attempts {
	var kept []jobs.Attempts
	for _, a := range slices.Collect(maps.Values(l.attempts)) {
		if keep(a) {
			kept = append(kept, a)
		}
	}
	slices.SortFunc(kept, order)
	return kept
}

// fakeClock is a clock that moves when the test advances it. It tells the test each wait the
// runner begins: the runner begins one each time it is done with what woke it.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []timer
	waits  chan time.Duration
}

type timer struct {
	at time.Time
	c  chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(1_800_000_000, 0).UTC(), waits: make(chan time.Duration, 1000)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	fired := make(chan time.Time, 1)
	c.mu.Lock()
	if d <= 0 {
		fired <- c.now
	} else {
		c.timers = append(c.timers, timer{at: c.now.Add(d), c: fired})
	}
	c.mu.Unlock()
	c.waits <- d
	return fired
}

// advance moves the clock by d, and fires the waits that are over.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	pending := c.timers[:0]
	for _, tm := range c.timers {
		if tm.at.After(c.now) {
			pending = append(pending, tm)
			continue
		}
		tm.c <- c.now
	}
	c.timers = pending
}

// idle waits until the runner begins its next wait, done with what woke it, and returns how long
// it waits.
func (c *fakeClock) idle(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c.waits:
		return d
	case <-time.After(bound):
		require.FailNow(t, "the runner began no wait")
		return 0
	}
}

// fakeWork is a Work whose items wait for the test to end them. The items ready are those of due;
// an item that succeeds leaves it.
type fakeWork struct {
	name string

	mu       sync.Mutex
	due      []string
	dueErr   error
	duePanic bool

	// asked receives the limit of each call of Due, and runs each call of Run.
	asked    chan int
	runs     chan *call
	released chan struct{}
}

// call is a run of an item, which ends when the test says.
type call struct {
	key    string
	ctx    context.Context
	result chan error
}

// errPanic has the call it ends panic.
var errPanic = errors.New("panic")

// errReleased ends the calls of a work its test is over with.
var errReleased = errors.New("RELEASED")

func newFakeWork(name string, due ...string) *fakeWork {
	return &fakeWork{
		name:     name,
		due:      due,
		asked:    make(chan int, 1000),
		runs:     make(chan *call, 1000),
		released: make(chan struct{}),
	}
}

func (w *fakeWork) Name() string { return w.name }

func (w *fakeWork) Due(_ context.Context, limit int) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked <- limit
	if w.duePanic {
		panic("the table of the work broke")
	}
	if w.dueErr != nil {
		return nil, w.dueErr
	}
	return slices.Clone(w.due[:min(limit, len(w.due))]), nil
}

func (w *fakeWork) Run(ctx context.Context, key string) error {
	c := &call{key: key, ctx: ctx, result: make(chan error)}
	w.runs <- c
	var err error
	select {
	case err = <-c.result:
	case <-w.released:
		return errReleased
	}
	if errors.Is(err, errPanic) {
		panic("the item broke")
	}
	if err == nil {
		w.mu.Lock()
		w.due = slices.DeleteFunc(w.due, func(k string) bool { return k == key })
		w.mu.Unlock()
	}
	return err
}

// setDue makes keys the items ready.
func (w *fakeWork) setDue(keys ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.due = keys
}

// failDue has Due fail with err, or no more for nil.
func (w *fakeWork) failDue(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dueErr = err
}

// panicDue has Due panic, or no more for false.
func (w *fakeWork) panicDue(panics bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.duePanic = panics
}

// next returns the next item the runner runs.
func (w *fakeWork) next(t *testing.T) *call {
	t.Helper()
	select {
	case c := <-w.runs:
		return c
	case <-time.After(bound):
		require.FailNow(t, "the runner ran no item")
		return nil
	}
}

// limit returns the limit of the next call of Due.
func (w *fakeWork) limit(t *testing.T) int {
	t.Helper()
	select {
	case limit := <-w.asked:
		return limit
	case <-time.After(bound):
		require.FailNow(t, "the runner did not ask for the items")
		return 0
	}
}

// release ends every call that waits and every call to come.
func (w *fakeWork) release() {
	close(w.released)
}

// finish ends the call with err.
func (c *call) finish(err error) {
	c.result <- err
}

// syncBuffer is a log the runner writes from its goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
