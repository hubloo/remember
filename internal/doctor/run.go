package doctor

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Timeout bounds each check that does not say how long it needs: a server that hangs, or a
// program that never answers, holds the doctor no longer.
const Timeout = 10 * time.Second

// Bounded is a Check that needs another deadline than Timeout, such as one that reads a large file
// whole.
type Bounded interface {
	Check
	// Timeout is how long the check may run.
	Timeout() time.Duration
}

// Report is what a check found, under its name.
type Report struct {
	Name string
	Result
}

// Run runs every check at once, each within its deadline, and returns their reports in the order
// of checks, whatever order they end in. A check that does not answer by its deadline is reported
// as failed, and one that panics as broken: neither holds the others back.
func Run(ctx context.Context, checks []Check) []Report {
	ends := make([]chan Result, len(checks))
	for i, check := range checks {
		ends[i] = make(chan Result, 1)
		go func() { ends[i] <- runOne(ctx, check) }()
	}
	reports := make([]Report, len(checks))
	for i, check := range checks {
		reports[i] = Report{Name: check.Name(), Result: <-ends[i]}
	}
	return reports
}

// runOne runs check within its deadline.
func runOne(ctx context.Context, check Check) Result {
	timeout := Timeout
	if bounded, ok := check.(Bounded); ok {
		timeout = bounded.Timeout()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The check runs on its own, so that one that ignores its deadline is left behind: the
	// process ends without waiting for it.
	end := make(chan Result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				end <- Fail(fmt.Sprintf("the check broke: %v", r), "report it, with this line, at https://github.com/hubloo/remember/issues")
			}
		}()
		end <- check.Run(ctx)
	}()
	select {
	case result := <-end:
		return result
	case <-ctx.Done():
	}
	// A check that answered as its deadline passed says more than its deadline does.
	select {
	case result := <-end:
		return result
	default:
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Fail(fmt.Sprintf("no answer within %s", timeout), "run the doctor again; if it is slow again, what this check looks at hangs")
	}
	return Fail("stopped before it answered", "run the doctor again")
}
