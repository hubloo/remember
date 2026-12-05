// Package doctor says what is wrong with Remember on this machine, and how to fix it: the home
// folder and the agents of every machine, and the server, its account and its database where the
// server keeps its memory. Each Check looks at one thing and answers a Result: ok, warn or fail,
// what it found in a line, and how to fix it in another. `remember doctor` runs them all at once,
// each within its deadline, prints them in a fixed order, and fails when one fails.
package doctor

import "context"

// Status is how a check found what it looks at.
type Status int

// The statuses of a check, from the best to the worst.
const (
	// StatusOK is a check that found nothing to fix.
	StatusOK Status = iota
	// StatusWarn is a check that found something to fix while Remember still works: it fails
	// nothing.
	StatusWarn
	// StatusFail is a check that found what keeps Remember from working as it should.
	StatusFail
)

// String is the word of the status in the report: ok, warn or fail.
func (s Status) String() string {
	switch s {
	case StatusOK:
		return "ok"
	case StatusWarn:
		return "warn"
	case StatusFail:
		return "fail"
	}
	return "unknown"
}

// Result is what a check found.
type Result struct {
	Status Status
	// Finding says what the check found, in one line.
	Finding string
	// Fix says how to fix it, in one line; empty for a check that is ok.
	Fix string
}

// OK is the result of a check that found nothing to fix.
func OK(finding string) Result {
	return Result{Status: StatusOK, Finding: finding}
}

// Warn is the result of a check that found something to fix while Remember still works.
func Warn(finding, fix string) Result {
	return Result{Status: StatusWarn, Finding: finding, Fix: fix}
}

// Fail is the result of a check that found what keeps Remember from working as it should.
func Fail(finding, fix string) Result {
	return Result{Status: StatusFail, Finding: finding, Fix: fix}
}

// Check looks at one thing Remember needs. Its Result never holds a key, a token, an account
// email nor anything a session holds: it is printed as it is.
type Check interface {
	// Name names the check in the report, in a lowercase word or two joined by a hyphen: home,
	// claude-code.
	Name() string
	// Run looks and says what it found. It answers by the deadline of ctx, which the runner gives:
	// a check that does not is reported as failed.
	Run(ctx context.Context) Result
}
