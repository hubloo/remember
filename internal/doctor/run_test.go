package doctor_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/doctor"
)

// check is a Check of a name that runs run.
type check struct {
	name    string
	run     func(ctx context.Context) doctor.Result
	timeout time.Duration
}

func (c check) Name() string { return c.name }

func (c check) Run(ctx context.Context) doctor.Result { return c.run(ctx) }

// bounded is a check that needs its own deadline.
type bounded struct{ check }

func (b bounded) Timeout() time.Duration { return b.timeout }

// answers is a check named name that answers result at once.
func answers(name string, result doctor.Result) doctor.Check {
	return check{name: name, run: func(context.Context) doctor.Result { return result }}
}

func TestRunReportsEachCheckInTheOrderGiven(t *testing.T) {
	t.Parallel()
	// The first check ends last: it waits for the second to have answered.
	second := make(chan struct{})
	checks := []doctor.Check{
		check{name: "first", run: func(context.Context) doctor.Result {
			<-second
			return doctor.OK("first")
		}},
		check{name: "second", run: func(context.Context) doctor.Result {
			defer close(second)
			return doctor.Warn("second", "fix it")
		}},
		answers("third", doctor.Fail("third", "fix it")),
	}

	reports := doctor.Run(t.Context(), checks)

	assert.Equal(t, []doctor.Report{
		{Name: "first", Result: doctor.OK("first")},
		{Name: "second", Result: doctor.Warn("second", "fix it")},
		{Name: "third", Result: doctor.Fail("third", "fix it")},
	}, reports)
}

func TestRunRunsTheChecksAtOnce(t *testing.T) {
	t.Parallel()
	// Each check answers once every check has started: run one after the other, they would wait
	// for their deadline.
	const n = 4
	var started sync.WaitGroup
	started.Add(n)
	all := make(chan struct{})
	go func() { started.Wait(); close(all) }()
	checks := make([]doctor.Check, n)
	for i := range checks {
		checks[i] = check{name: "waits", run: func(ctx context.Context) doctor.Result {
			started.Done()
			select {
			case <-all:
				return doctor.OK("together")
			case <-ctx.Done():
				return doctor.Fail("alone", "")
			}
		}}
	}

	for _, report := range doctor.Run(t.Context(), checks) {
		assert.Equal(t, doctor.OK("together"), report.Result)
	}
}

func TestRunGivesEachCheckItsDeadline(t *testing.T) {
	t.Parallel()
	var deadline time.Time
	checks := []doctor.Check{check{name: "reads", run: func(ctx context.Context) doctor.Result {
		deadline, _ = ctx.Deadline()
		return doctor.OK("read")
	}}}
	before := time.Now()

	doctor.Run(t.Context(), checks)

	assert.WithinDuration(t, before.Add(doctor.Timeout), deadline, doctor.Timeout/2)
}

func TestRunGivesABoundedCheckItsOwnDeadline(t *testing.T) {
	t.Parallel()
	var deadline time.Time
	checks := []doctor.Check{bounded{check{name: "slow", timeout: time.Hour, run: func(ctx context.Context) doctor.Result {
		deadline, _ = ctx.Deadline()
		return doctor.OK("read")
	}}}}
	before := time.Now()

	doctor.Run(t.Context(), checks)

	assert.WithinDuration(t, before.Add(time.Hour), deadline, time.Minute)
}

func TestRunFailsACheckThatOutlivesItsDeadline(t *testing.T) {
	t.Parallel()
	hung := make(chan struct{})
	t.Cleanup(func() { close(hung) })
	checks := []doctor.Check{
		bounded{check{name: "hangs", timeout: time.Millisecond, run: func(context.Context) doctor.Result {
			<-hung
			return doctor.OK("too late")
		}}},
		answers("next", doctor.OK("fine")),
	}

	reports := doctor.Run(t.Context(), checks)

	assert.Equal(t, doctor.StatusFail, reports[0].Status)
	assert.Equal(t, "no answer within 1ms", reports[0].Finding)
	assert.NotEmpty(t, reports[0].Fix)
	assert.Equal(t, doctor.OK("fine"), reports[1].Result, "a check that hangs holds no other back")
}

func TestRunKeepsWhatACheckAnswersAtItsDeadline(t *testing.T) {
	t.Parallel()
	checks := []doctor.Check{bounded{check{name: "late", timeout: time.Millisecond, run: func(ctx context.Context) doctor.Result {
		<-ctx.Done()
		return doctor.Fail("the server did not answer: "+ctx.Err().Error(), "start it")
	}}}}

	reports := doctor.Run(t.Context(), checks)

	// The runner may see the deadline before the answer: either way, the check fails.
	assert.Equal(t, doctor.StatusFail, reports[0].Status)
}

func TestRunStopsWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	hung := make(chan struct{})
	t.Cleanup(func() { close(hung) })
	checks := []doctor.Check{check{name: "hangs", run: func(context.Context) doctor.Result {
		<-hung
		return doctor.OK("too late")
	}}}

	reports := doctor.Run(ctx, checks)

	assert.Equal(t, doctor.Fail("stopped before it answered", "run the doctor again"), reports[0].Result)
}

func TestRunReportsACheckThatPanicsAsBroken(t *testing.T) {
	t.Parallel()
	checks := []doctor.Check{
		check{name: "panics", run: func(context.Context) doctor.Result { panic("nil map") }},
		answers("next", doctor.OK("fine")),
	}

	reports := doctor.Run(t.Context(), checks)

	require.Len(t, reports, 2)
	assert.Equal(t, doctor.StatusFail, reports[0].Status)
	assert.Equal(t, "the check broke: nil map", reports[0].Finding)
	assert.Contains(t, reports[0].Fix, "github.com/hubloo/remember/issues")
	assert.Equal(t, doctor.OK("fine"), reports[1].Result)
}
