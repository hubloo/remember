package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
)

// errBroken is the failure of an item, with a code as a domain error has one.
var errBroken = errors.New("ITEM_BROKEN")

// harness is a runner started for a test, and what it reads and writes.
type harness struct {
	runner jobs.Runner
	clock  *fakeClock
	ledger *fakeLedger
	waker  jobs.Wakers
	stop   func(context.Context) error
	logs   *syncBuffer
}

// start starts the runner of works, whose attempts ledger keeps. When the test ends, it ends the
// items that still run, and stops the runner.
func start(t *testing.T, ledger *fakeLedger, works ...jobs.Registration) *harness {
	t.Helper()
	h := &harness{clock: newFakeClock(), ledger: ledger, logs: &syncBuffer{}}
	runner, waker, stop, err := jobs.StartRunner(works, ledger, h.clock, zerolog.New(h.logs))
	require.NoError(t, err)
	h.runner, h.waker, h.stop = runner, waker, stop
	t.Cleanup(func() {
		for _, reg := range works {
			if w, ok := reg.Work().(*fakeWork); ok {
				w.release()
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), bound)
		defer cancel()
		assert.NoError(t, stop(ctx))
	})
	return h
}

// without returns all but the attempts of the item key, which runs.
func without(all []jobs.Attempts, key string) []jobs.Attempts {
	return slices.DeleteFunc(all, func(a jobs.Attempts) bool { return a.Key == key })
}

// attempts returns the attempts of the item key of the journal, failed count times, the last with
// errBroken, which may run again at next.
func attempts(key string, count int, next time.Time) jobs.Attempts {
	return jobs.Attempts{Work: "journal", Key: key, Count: count, Error: "ITEM_BROKEN", NextAt: next}
}

func TestTheRunnerRunsTheItemsReadyTheOldestFirst(t *testing.T) {
	w := newFakeWork("journal", "a", "b")
	h := start(t, newFakeLedger(), jobs.Register(w))

	assert.Equal(t, 1, w.limit(t), "one worker asks for one item")
	first := w.next(t)
	assert.Equal(t, "a", first.key)
	h.clock.idle(t)
	first.finish(nil)
	second := w.next(t)
	assert.Equal(t, "b", second.key)
	h.clock.idle(t)
	second.finish(nil)

	assert.Equal(t, jobs.PollEvery, h.clock.idle(t), "with nothing ready, the runner waits for the next poll")
	assert.Empty(t, w.runs)
	assert.Empty(t, h.ledger.all())
}

func TestTheRunnerRunsAsManyItemsAtOnceAsTheWorkHasWorkers(t *testing.T) {
	w := newFakeWork("journal", "a", "b", "c")
	h := start(t, newFakeLedger(), jobs.Register(w, jobs.Workers(2)))

	assert.Equal(t, 2, w.limit(t))
	h.clock.idle(t)
	running := map[string]*call{}
	for range 2 {
		c := w.next(t)
		running[c.key] = c
	}
	require.Contains(t, running, "a")
	require.Contains(t, running, "b")
	assert.Empty(t, w.runs, "two workers run two items at once")

	running["a"].finish(nil)

	assert.Equal(t, "c", w.next(t).key)
}

func TestTheRunnerNeverRunsAnItemTwiceAtOnce(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w, jobs.Workers(2)))
	a := w.next(t)
	h.clock.idle(t)
	w.limit(t)

	h.waker.Wake("journal")

	assert.Equal(t, 2, w.limit(t), "one free worker, and the item running, which comes first")
	h.clock.idle(t)
	assert.Empty(t, w.runs, "the item ready runs already")
	a.finish(nil)
	assert.Equal(t, jobs.PollEvery, h.clock.idle(t))
	assert.Empty(t, w.runs)
}

func TestAWorkWokenIsAskedForItsItemsAtOnce(t *testing.T) {
	w := newFakeWork("journal")
	h := start(t, newFakeLedger(), jobs.Register(w), jobs.Register(newFakeWork("embedding")))
	h.clock.idle(t)
	h.clock.idle(t)

	w.setDue("a")
	h.waker.Wake("journal")

	assert.Equal(t, "a", w.next(t).key)
}

func TestAWorkIsAskedForItsItemsAtEachPoll(t *testing.T) {
	w := newFakeWork("journal")
	h := start(t, newFakeLedger(), jobs.Register(w))
	require.Equal(t, jobs.PollEvery, h.clock.idle(t))

	w.setDue("a")
	h.clock.advance(jobs.PollEvery)

	assert.Equal(t, "a", w.next(t).key)
}

func TestAFailureRunsAgainAfterItsBackoffUntilItIsSetAside(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	began := h.clock.Now()
	h.clock.idle(t)

	for n := 1; n < jobs.MaxAttempts; n++ {
		w.next(t).finish(errBroken)

		assert.Equal(t, jobs.PollEvery, h.clock.idle(t), "the runner polls while the item waits")
		next := h.clock.Now().Add(jobs.Backoff(n))
		assert.Equal(t, []jobs.Attempts{attempts("a", n, next)}, h.ledger.all())
		for h.clock.Now().Before(next) {
			assert.Empty(t, w.runs, "the item waits for its backoff after failure %d", n)
			h.clock.advance(min(jobs.PollEvery, next.Sub(h.clock.Now())))
			h.clock.idle(t)
		}
	}
	w.next(t).finish(errBroken)

	now := h.clock.Now()
	h.clock.idle(t)
	setAside := attempts("a", jobs.MaxAttempts, now.Add(jobs.Backoff(jobs.MaxAttempts)))
	setAside.SetAsideAt = now
	assert.Equal(t, []jobs.Attempts{setAside}, h.ledger.all())
	reported, err := h.runner.SetAside(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []jobs.Attempts{setAside}, reported, "the doctor reports the item")
	assert.Equal(t, 15*time.Minute, now.Sub(began), "1, 2, 4 then 8 minutes")
	assert.Contains(t, h.logs.String(), `"message":"item set aside"`)
	h.clock.advance(24 * time.Hour)
	h.clock.idle(t)
	assert.Empty(t, w.runs, "an item set aside does not run again")
}

func TestASuccessForgetsTheAttemptsOfItsItem(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	w.next(t).finish(errBroken)
	h.clock.idle(t)
	h.clock.advance(jobs.Backoff(1))
	h.clock.idle(t)

	w.next(t).finish(nil)

	h.clock.idle(t)
	assert.Empty(t, h.ledger.all())
}

func TestARestartPicksUpWhereTheRunnerWas(t *testing.T) {
	now := newFakeClock().Now()
	setAside := attempts("b", jobs.MaxAttempts, now)
	setAside.SetAsideAt = now
	ledger := newFakeLedger(attempts("a", 2, now.Add(5*time.Minute)), setAside)
	// The work leaves out b, set aside.
	w := newFakeWork("journal", "a", "c")
	h := start(t, ledger, jobs.Register(w))

	assert.Equal(t, 2, w.limit(t), "the item waiting for its next try comes first, the one set aside is left out")
	c := w.next(t)
	assert.Equal(t, "c", c.key)
	h.clock.idle(t)
	c.finish(nil)
	h.clock.idle(t)
	h.clock.advance(5*time.Minute - time.Second)
	h.clock.idle(t)
	assert.Empty(t, w.runs, "a waits for its next try")
	h.clock.advance(time.Second)

	assert.Equal(t, "a", w.next(t).key)
}

func TestAnItemSetAsideIsReleasedAfterThirtyDays(t *testing.T) {
	now := newFakeClock().Now()
	setAside := attempts("x", jobs.MaxAttempts, now)
	setAside.SetAsideAt = now.Add(-jobs.SetAsideFor + jobs.PollEvery)
	// The work leaves x out while it is set aside.
	w := newFakeWork("journal")
	h := start(t, newFakeLedger(setAside), jobs.Register(w))
	require.Equal(t, jobs.PollEvery, h.clock.idle(t))
	require.Equal(t, []jobs.Attempts{setAside}, h.ledger.all())

	h.clock.advance(jobs.PollEvery)

	h.clock.idle(t)
	assert.Empty(t, h.ledger.all())
	assert.Contains(t, h.logs.String(), `"message":"item set aside released"`)
	w.setDue("x")
	h.waker.Wake("journal")
	assert.Equal(t, "x", w.next(t).key, "the work gives x again, for new tries")
	h.clock.idle(t)
	require.Len(t, h.ledger.all(), 1)
	assert.Equal(t, 1, h.ledger.all()[0].Count)
}

func TestTheRunnerAsksForNoPlaceForTheItemsSetAside(t *testing.T) {
	now := newFakeClock().Now()
	var seed []jobs.Attempts
	for _, key := range []string{"x", "y", "z"} {
		a := attempts(key, jobs.MaxAttempts, now)
		a.SetAsideAt = now
		seed = append(seed, a)
	}
	w := newFakeWork("journal", "a")
	start(t, newFakeLedger(seed...), jobs.Register(w))

	assert.Equal(t, 1, w.limit(t), "the work leaves them out")
	assert.Equal(t, "a", w.next(t).key)
}

func TestTheRunnerForgetsTheAttemptsOfAnItemNoLongerReady(t *testing.T) {
	now := newFakeClock().Now()
	setAside := attempts("y", jobs.MaxAttempts, now)
	setAside.SetAsideAt = now
	ledger := newFakeLedger(attempts("x", 2, now.Add(time.Minute)), setAside)
	w := newFakeWork("journal", "a")
	h := start(t, ledger, jobs.Register(w))

	assert.Equal(t, 2, w.limit(t))
	h.clock.idle(t)

	assert.Equal(t, []jobs.Attempts{setAside}, without(ledger.all(), "a"), "the work no longer gives x, and leaves y out")
}

func TestTheRunnerKeepsTheAttemptsOfTheItemsBeyondTheItemsItAskedFor(t *testing.T) {
	now := newFakeClock().Now()
	waiting := attempts("x", 2, now.Add(time.Minute))
	w := newFakeWork("journal", "a", "b")
	h := start(t, newFakeLedger(waiting), jobs.Register(w))

	assert.Equal(t, 2, w.limit(t))
	h.clock.idle(t)

	assert.Equal(t, []jobs.Attempts{waiting}, without(h.ledger.all(), "a"), "x may come after a and b")
}

func TestTheRunnerKeepsTheAttemptsOfAnItemThatRuns(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w, jobs.Workers(2)))
	h.clock.idle(t)
	w.next(t).finish(errBroken)
	h.clock.idle(t)
	h.clock.advance(jobs.Backoff(1))
	h.clock.idle(t)
	again := w.next(t)

	w.setDue()
	h.waker.Wake("journal")

	h.clock.idle(t)
	assert.Len(t, h.ledger.all(), 1)
	again.finish(nil)
	h.clock.idle(t)
	assert.Empty(t, h.ledger.all())
}

func TestARunCountsAsAFailureUntilItEnds(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	a := w.next(t)
	h.clock.idle(t)

	unfinished := attempts("a", 1, h.clock.Now().Add(jobs.Backoff(1)))
	unfinished.Error = "JOB_UNFINISHED"
	assert.Equal(t, []jobs.Attempts{unfinished}, h.ledger.all(), "a run that takes the server down is counted")
	a.finish(nil)
	h.clock.idle(t)
	assert.Empty(t, h.ledger.all())
}

func TestAnItemWhoseLastTryTookTheServerDownIsSetAside(t *testing.T) {
	now := newFakeClock().Now()
	unfinished := attempts("a", jobs.MaxAttempts, now.Add(-time.Minute))
	unfinished.Error = "JOB_UNFINISHED"
	// The work leaves a out once the runner set it aside, as it reads the attempts.
	w := newFakeWork("journal", "b")
	h := start(t, newFakeLedger(unfinished), jobs.Register(w))

	assert.Equal(t, 1, w.limit(t))
	assert.Equal(t, "b", w.next(t).key)
	setAside := unfinished
	setAside.SetAsideAt = now
	reported, err := h.runner.SetAside(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []jobs.Attempts{setAside}, reported)
}

func TestAnOutageGivesTheItemBackTheAttemptsItHad(t *testing.T) {
	now := newFakeClock().Now()
	failed := attempts("a", 2, now)
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(failed), jobs.Register(w))
	a := w.next(t)
	h.clock.idle(t)

	a.finish(jobs.ErrLater)

	h.clock.idle(t)
	assert.Equal(t, []jobs.Attempts{failed}, h.ledger.all())
}

func TestTheRunnerKeepsTheCodeOfAnErrorAlone(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)

	w.next(t).finish(fmt.Errorf("write the entry of %q: %w", "the user asked for the deploy key", errBroken))

	h.clock.idle(t)
	require.Len(t, h.ledger.all(), 1)
	assert.Equal(t, "ITEM_BROKEN", h.ledger.all()[0].Error)
	assert.Contains(t, h.logs.String(), `"error":"ITEM_BROKEN"`)
	assert.NotContains(t, h.logs.String(), "deploy key")
}

func TestAnItemThatPanicsFailsAndTheRunnerGoesOn(t *testing.T) {
	w := newFakeWork("journal", "a", "b")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)

	w.next(t).finish(errPanic)

	assert.Equal(t, "b", w.next(t).key)
	h.clock.idle(t)
	require.Len(t, without(h.ledger.all(), "b"), 1)
	assert.Equal(t, "JOB_PANICKED", without(h.ledger.all(), "b")[0].Error)
	assert.Contains(t, h.logs.String(), `"message":"item panicked"`)
	assert.NotContains(t, h.logs.String(), "the item broke", "the value of the panic could hold what the item holds")
}

func TestAWorkWhoseItemsPanicIsAskedAgainAtTheNextPoll(t *testing.T) {
	w := newFakeWork("journal", "a")
	w.panicDue(true)
	h := start(t, newFakeLedger(), jobs.Register(w))

	assert.Equal(t, jobs.PollEvery, h.clock.idle(t))
	assert.Contains(t, h.logs.String(), `"message":"work panicked"`)
	assert.Contains(t, h.logs.String(), `"error":"JOB_PANICKED"`)
	assert.NotContains(t, h.logs.String(), "the table of the work broke")
	w.panicDue(false)
	h.clock.advance(jobs.PollEvery)

	assert.Equal(t, "a", w.next(t).key)
}

func TestAnItemPastTheDeadlineOfItsWorkIsCancelledAndFails(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w, jobs.Deadline(30*time.Second)))
	a := w.next(t)
	require.Equal(t, 30*time.Second, h.clock.idle(t), "the runner looks again at the deadline")
	require.NoError(t, a.ctx.Err())

	h.clock.advance(30 * time.Second)

	assert.Equal(t, jobs.PollEvery, h.clock.idle(t))
	require.Error(t, a.ctx.Err(), "the item is cancelled")
	assert.Contains(t, h.logs.String(), `"message":"item past its deadline"`)
	h.clock.advance(jobs.PollEvery)
	h.clock.idle(t)
	assert.Empty(t, w.runs, "an item that goes on past its deadline holds its worker")
	a.finish(fmt.Errorf("call the model: %w: %w", jobs.ErrLater, a.ctx.Err()))
	h.clock.idle(t)
	overdue := attempts("a", 1, h.clock.Now().Add(jobs.Backoff(1)))
	overdue.Error = "JOB_DEADLINE"
	assert.Equal(t, []jobs.Attempts{overdue}, h.ledger.all(), "a deadline is a failure, an outage or not")
}

func TestTheDeadlineOfAnItemComesWhileItsWorkIsHeld(t *testing.T) {
	w := newFakeWork("journal", "a", "b")
	h := start(t, newFakeLedger(), jobs.Register(w, jobs.Workers(2), jobs.Deadline(30*time.Second)))
	h.clock.idle(t)
	first, second := w.next(t), w.next(t)

	first.finish(jobs.ErrLater)

	assert.Equal(t, 30*time.Second, h.clock.idle(t), "the deadline comes before the end of the hold")
	h.clock.advance(30 * time.Second)
	h.clock.idle(t)
	require.Error(t, second.ctx.Err())
}

func TestCodeFindsTheCodeOfAnError(t *testing.T) {
	for want, err := range map[string]error{
		"ITEM_BROKEN":       errBroken,
		"MODEL_FAILED":      fmt.Errorf("write the entry: %w", fmt.Errorf("call the model: %w", errors.New("MODEL_FAILED"))),
		"STORE_NESTED":      errors.Join(errors.New("no code here"), fmt.Errorf("begin: %w", errors.New("STORE_NESTED"))),
		"DEADLINE_EXCEEDED": fmt.Errorf("call the model: %w", context.DeadlineExceeded),
		"CANCELED":          fmt.Errorf("call the model: %w", context.Canceled),
		"UNKNOWN":           errors.Join(errors.New("no code here"), errors.New("Nor Here")),
		"X1_2":              errors.New("X1_2"),
		"MODEL_TIMEOUT":     fmt.Errorf("%w: %w", jobs.ErrLater, errors.New("MODEL_TIMEOUT")),
		"JOB_LATER":         fmt.Errorf("embed the documents: %w", jobs.ErrLater),
		"MODEL_CREDENTIALS_REFUSED": fmt.Errorf("%w: %w", jobs.ErrHeld,
			fmt.Errorf("%w: %w", errors.New("MODEL_CREDENTIALS_REFUSED"), errors.New("MODEL_CREDENTIALS_UNAVAILABLE"))),
		"JOB_HELD": fmt.Errorf("write the entry: %w", jobs.ErrHeld),
		"MODEL_CREDENTIALS_UNAVAILABLE": fmt.Errorf("write the entry: %w",
			jobs.Held(7, fmt.Errorf("call the model: %w", errors.New("MODEL_CREDENTIALS_UNAVAILABLE")))),
	} {
		assert.Equal(t, want, jobs.Code(err), "%v", err)
	}
	assert.Equal(t, "UNKNOWN", jobs.Code(fmt.Errorf("the line %s", "THE_USER_TYPED_THIS in a sentence")))
}

func TestAnOutageHoldsTheWorkWithoutCountingAgainstTheItem(t *testing.T) {
	outage := fmt.Errorf("%w: %w", jobs.ErrLater, errors.New("MODEL_UNAVAILABLE"))
	w := newFakeWork("journal", "a", "b")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	w.limit(t)

	w.next(t).finish(outage)

	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t), "the work is held")
	assert.Empty(t, h.ledger.all(), "an outage is no failure of the item")
	assert.Contains(t, h.logs.String(), `"error":"MODEL_UNAVAILABLE"`)
	h.waker.Wake("journal")
	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t), "a wake does not lift the hold")
	assert.Empty(t, w.asked, "a work held is not asked for its items")
	h.clock.advance(jobs.Backoff(1))
	h.clock.idle(t)
	a := w.next(t)
	assert.Equal(t, "a", a.key)
	a.finish(outage)
	assert.Equal(t, jobs.Backoff(2), h.clock.idle(t), "a second outage in a row holds the work longer")
	h.clock.advance(jobs.Backoff(2))
	h.clock.idle(t)
	w.next(t).finish(nil)

	b := w.next(t)
	assert.Equal(t, "b", b.key, "a success ends the outage")
	h.clock.idle(t)
	b.finish(nil)
	h.clock.idle(t)
	assert.Empty(t, h.ledger.all())
}

// heldPerson is the person of the items held in the tests.
const heldPerson = 7

// errRefused is the failure of an item of heldPerson, whose credentials the provider refuses.
var errRefused = jobs.Held(heldPerson, errors.New("MODEL_CREDENTIALS_REFUSED"))

func TestAnItemHeldForItsPersonWaitsWithoutHoldingTheOtherItems(t *testing.T) {
	w := newFakeWork("journal", "a", "b")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)

	w.next(t).finish(errRefused)

	b := w.next(t)
	assert.Equal(t, "b", b.key, "the other items of the work go on")
	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t), "the item held waits for its backoff")
	assert.Empty(t, without(h.ledger.all(), "b"), "a hold is no failure of the item")
	assert.Contains(t, h.logs.String(), `"error":"MODEL_CREDENTIALS_REFUSED"`)
	assert.Contains(t, h.logs.String(), `"message":"item held by the credentials of its person"`)
	b.finish(nil)
	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t))
	assert.Empty(t, w.runs)
	h.clock.advance(jobs.Backoff(1))
	a := w.next(t)
	assert.Equal(t, "a", a.key)
	h.clock.idle(t)
	a.finish(errRefused)
	h.clock.idle(t)
	h.clock.advance(jobs.Backoff(1))
	h.clock.idle(t)
	assert.Empty(t, w.runs, "a second hold in a row holds the item longer")
	h.clock.advance(jobs.Backoff(1))
	w.next(t).finish(nil)
	h.clock.idle(t)
	assert.Equal(t, jobs.PollEvery, h.clock.idle(t))
	assert.Empty(t, h.ledger.all())
}

func TestAnItemHeldForItsPersonGetsBackTheAttemptsItHad(t *testing.T) {
	now := newFakeClock().Now()
	failed := attempts("a", 2, now)
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(failed), jobs.Register(w))
	a := w.next(t)
	h.clock.idle(t)

	a.finish(errRefused)

	h.clock.idle(t)
	assert.Empty(t, w.runs, "held, though its next try has come")
	assert.Equal(t, []jobs.Attempts{failed}, h.ledger.all())
}

func TestAReleaseRunsTheItemsHeldAtOnce(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	w.next(t).finish(errRefused)
	require.Equal(t, jobs.Backoff(1), h.clock.idle(t))

	h.waker.ReleaseHeld(heldPerson)

	assert.Equal(t, "a", w.next(t).key, "credentials changed: the item runs at once")
}

func TestAReleaseOfAnotherPersonLeavesTheItemsHeld(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	w.next(t).finish(errRefused)
	require.Equal(t, jobs.Backoff(1), h.clock.idle(t))

	h.waker.ReleaseHeld(heldPerson + 1)

	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t), "the credentials of another person changed")
	assert.Empty(t, w.runs)
	h.waker.ReleaseHeld(heldPerson)
	assert.Equal(t, "a", w.next(t).key)
}

func TestAHoldOfNoPersonWaitsForItsBackoffWhateverIsReleased(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	w.next(t).finish(fmt.Errorf("%w: %w", jobs.ErrHeld, errors.New("MODEL_CREDENTIALS_UNAVAILABLE")))
	require.Equal(t, jobs.Backoff(1), h.clock.idle(t))

	h.waker.ReleaseHeld(heldPerson)

	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t))
	assert.Empty(t, w.runs)
	h.clock.advance(jobs.Backoff(1))
	assert.Equal(t, "a", w.next(t).key)
}

func TestHeldNamesTheHoldAndWhatFailed(t *testing.T) {
	err := jobs.Held(heldPerson, errors.New("MODEL_CREDENTIALS_REFUSED"))

	require.ErrorIs(t, err, jobs.ErrHeld)
	person, named := jobs.HeldPerson(fmt.Errorf("run: %w", err))
	assert.True(t, named)
	assert.Equal(t, int64(heldPerson), person)
	_, named = jobs.HeldPerson(fmt.Errorf("%w: refused", jobs.ErrHeld))
	assert.False(t, named, "a hold Held did not make names no person")
	assert.Equal(t, "JOB_HELD: MODEL_CREDENTIALS_REFUSED", err.Error())
	assert.Equal(t, "JOB_HELD: no error given", jobs.Held(heldPerson, nil).Error())
	assert.Equal(t, "JOB_HELD", jobs.Code(jobs.Held(heldPerson, nil)))
}

func TestAnItemThatRanAcrossAReleaseRunsAgainAtOnce(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	a := w.next(t)
	h.waker.ReleaseHeld(heldPerson)
	h.clock.idle(t)

	a.finish(errRefused)

	assert.Equal(t, "a", w.next(t).key, "the item met the credentials before the release")
}

func TestAnItemThatRanAcrossAReleaseOfAnotherPersonIsHeld(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	a := w.next(t)
	h.waker.ReleaseHeld(heldPerson + 1)
	h.clock.idle(t)

	a.finish(errRefused)

	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t))
	assert.Empty(t, w.runs)
}

func TestTheRunnerForgetsTheHoldOfAnItemNoLongerReady(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	w.next(t).finish(errRefused)
	require.Equal(t, jobs.Backoff(1), h.clock.idle(t))

	w.setDue()
	h.waker.Wake("journal")

	assert.Equal(t, jobs.PollEvery, h.clock.idle(t), "the hold of an item gone is forgotten")
	w.setDue("a")
	h.waker.Wake("journal")
	assert.Equal(t, "a", w.next(t).key, "the item ready again runs at once")
}

func TestAFailureForgetsTheHoldOfItsItem(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	w.next(t).finish(errRefused)
	h.clock.idle(t)
	h.clock.advance(jobs.Backoff(1))
	a := w.next(t)
	h.clock.idle(t)
	a.finish(errBroken)
	h.clock.idle(t)
	h.clock.advance(jobs.Backoff(1))
	again := w.next(t)
	h.clock.idle(t)

	again.finish(errRefused)
	h.clock.idle(t)
	h.clock.advance(jobs.Backoff(1))

	assert.Equal(t, "a", w.next(t).key, "the hold starts over after a failure")
}

func TestTheItemsThatMeetTheSameOutageHoldTheWorkOnce(t *testing.T) {
	w := newFakeWork("journal", "a", "b")
	h := start(t, newFakeLedger(), jobs.Register(w, jobs.Workers(2)))
	h.clock.idle(t)
	first, second := w.next(t), w.next(t)

	first.finish(jobs.ErrLater)
	h.clock.idle(t)
	second.finish(fmt.Errorf("embed: %w", jobs.ErrLater))

	assert.Equal(t, jobs.Backoff(1), h.clock.idle(t))
	assert.Contains(t, h.logs.String(), `"error":"JOB_LATER"`)
	h.clock.advance(jobs.Backoff(1))
	h.clock.idle(t)
	running := map[string]bool{w.next(t).key: true, w.next(t).key: true}
	assert.Equal(t, map[string]bool{"a": true, "b": true}, running)
}

func TestBackoffDoublesFromAMinuteToAnHour(t *testing.T) {
	var waits []time.Duration
	for n := 1; n <= 8; n++ {
		waits = append(waits, jobs.Backoff(n))
	}

	assert.Equal(t, []time.Duration{
		time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute,
		time.Hour, time.Hour,
	}, waits)
	assert.Equal(t, time.Hour, jobs.Backoff(1000))
}

func TestTheRunnerAsksAgainAtTheNextPollAfterADueThatFails(t *testing.T) {
	w := newFakeWork("journal", "a")
	w.failDue(errors.New("database is locked"))
	h := start(t, newFakeLedger(), jobs.Register(w))

	assert.Equal(t, jobs.PollEvery, h.clock.idle(t))
	assert.Contains(t, h.logs.String(), `"message":"ask a work for its items"`)
	w.failDue(nil)
	h.clock.advance(jobs.PollEvery)

	assert.Equal(t, "a", w.next(t).key)
}

func TestTheRunnerReadsTheAttemptsAgainAtTheNextPollAfterALedgerThatFails(t *testing.T) {
	ledger := newFakeLedger()
	ledger.failWith(errors.New("database is locked"))
	w := newFakeWork("journal", "a")
	h := start(t, ledger, jobs.Register(w))

	assert.Equal(t, jobs.PollEvery, h.clock.idle(t))
	assert.Contains(t, h.logs.String(), `"message":"read the attempts of a work"`)
	assert.Empty(t, w.asked, "the runner asks for no item before it knows those that failed")
	ledger.failWith(nil)
	h.clock.advance(jobs.PollEvery)

	assert.Equal(t, "a", w.next(t).key)
}

func TestTheRunnerKeepsTryingWhenTheLedgerFailsToKeepAttempts(t *testing.T) {
	ledger := newFakeLedger()
	w := newFakeWork("journal", "a")
	h := start(t, ledger, jobs.Register(w))
	h.clock.idle(t)
	ledger.failWith(errors.New("database is locked"))

	w.next(t).finish(errBroken)

	h.clock.idle(t)
	assert.Contains(t, h.logs.String(), `"message":"keep the attempts of an item"`)
	h.waker.Wake("journal")
	h.clock.idle(t)
	assert.Empty(t, w.runs, "the runner remembers the failure")
	h.clock.advance(jobs.Backoff(1))
	h.clock.idle(t)
	w.next(t).finish(nil)
	h.clock.idle(t)
	assert.Contains(t, h.logs.String(), `"message":"clear the attempts of an item"`)
}

func TestTheRunnerRefusesAWorkItCannotName(t *testing.T) {
	for name, works := range map[string][]jobs.Registration{
		"no work":       {jobs.Register(nil)},
		"no name":       {jobs.Register(named(""))},
		"capitals":      {jobs.Register(named("Journal"))},
		"underscores":   {jobs.Register(named("session_end"))},
		"a name twice":  {jobs.Register(named("journal")), jobs.Register(named("journal"))},
		"a last hyphen": {jobs.Register(named("session-"))},
		"two dots":      {jobs.Register(named("session..end"))},
	} {
		_, _, _, err := jobs.StartRunner(works, newFakeLedger(), newFakeClock(), zerolog.Nop())

		assert.Error(t, err, name)
	}
}

func TestTheRunnerTakesTheNamesOfWordsJoinedByDotsOrHyphens(t *testing.T) {
	works := []jobs.Registration{jobs.Register(named("journal.write")), jobs.Register(named("session-end2"))}

	_, _, stop, err := jobs.StartRunner(works, newFakeLedger(), newFakeClock(), zerolog.Nop())

	require.NoError(t, err)
	require.NoError(t, stop(t.Context()))
}

func TestStopWaitsForTheItemsThatRun(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	a := w.next(t)
	stopped := make(chan error, 1)

	go func() { stopped <- h.stop(t.Context()) }()
	a.finish(errBroken)

	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(bound):
		require.FailNow(t, "the stop did not end")
	}
	assert.Len(t, h.ledger.all(), 1, "the end of an item that ran through the stop is kept")
}

// receive returns what c receives next; it fails the test, saying what it waited for, when c
// receives nothing within bound.
func receive[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(bound):
		require.FailNow(t, "waited in vain: "+what)
		var zero T
		return zero
	}
}

func TestStopCancelsTheItemsThatRunPastItsGraceWithoutCountingThem(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	h.clock.idle(t)
	a := w.next(t)
	stopped := make(chan error, 1)

	go func() { stopped <- h.stop(t.Context()) }()

	assert.Equal(t, jobs.StopGrace, h.clock.idle(t))
	require.NoError(t, a.ctx.Err(), "the item runs through the grace")
	h.clock.advance(jobs.StopGrace)
	receive(t, a.ctx.Done(), "the stop cancels the item")
	a.finish(fmt.Errorf("call the model: %w", a.ctx.Err()))
	require.NoError(t, receive(t, stopped, "the stop ends"))
	assert.Empty(t, h.ledger.all(), "an item the stop cancelled runs again after the restart")
}

func TestStopKeepsTheSuccessOfAnItemItCancelled(t *testing.T) {
	ledger := newFakeLedger()
	w := newFakeWork("journal", "a")
	h := start(t, ledger, jobs.Register(w))
	h.clock.idle(t)
	w.next(t).finish(errBroken)
	h.clock.idle(t)
	h.clock.advance(jobs.Backoff(1))
	h.clock.idle(t)
	a := w.next(t)
	stopped := make(chan error, 1)
	go func() { stopped <- h.stop(t.Context()) }()
	h.clock.idle(t)
	h.clock.advance(jobs.StopGrace)
	receive(t, a.ctx.Done(), "the stop cancels the item")

	a.finish(nil)

	require.NoError(t, receive(t, stopped, "the stop ends"))
	assert.Empty(t, ledger.all(), "the item succeeded before it saw the cancel")
}

func TestStopGivesUpWhenItsContextEnds(t *testing.T) {
	w := newFakeWork("journal", "a")
	h := start(t, newFakeLedger(), jobs.Register(w))
	w.next(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := h.stop(ctx)

	require.ErrorIs(t, err, context.Canceled)
}
