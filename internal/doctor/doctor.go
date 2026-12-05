// Package doctor says what is wrong with Remember on this machine, and how to fix it: the home
// folder and the agents of every machine, and the server, its account and its database where the
// server keeps its memory. Each Check looks at one thing and answers a Result: ok, warn or fail,
// what it found in a line, and how to fix it in another. `remember doctor` runs them all at once,
// each within its deadline, prints them in a fixed order, and fails when one fails.
package doctor

import (
	"context"
	"errors"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/jobs"
)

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

// ErrNotInstalled is returned for a program that is not where it is looked for.
var ErrNotInstalled = errors.New("NOT_INSTALLED")

// Program is the program of an agent, or of a provider of models, found on the machine.
type Program struct {
	// Path is its executable.
	Path string
	// Version is its version as it prints it; empty when it printed none the doctor can read.
	Version string
}

// Agent is a coding agent Remember plugs into, as the doctor sees it on a machine. Each agent
// gives its own: no agent is known to the core.
type Agent interface {
	// Name names the agent on the command line and in the report: claude-code.
	Name() string
	// Title names the agent as people read it: Claude Code.
	Title() string
	// Find finds the program of the agent in the folders of path, a list as the PATH holds them,
	// or in the PATH of the doctor when path is empty, and reads its version: ErrNotInstalled when
	// none of them holds it.
	Find(ctx context.Context, path string) (Program, error)
	// Status tells how Remember stands in the settings of the agent the user runs, as `remember
	// setup` changes them, reading alone.
	Status(ctx context.Context) (agent.Status, error)
}

// Login is how the program of a provider authenticates for the account that runs it.
type Login struct {
	// LoggedIn tells whether it can authenticate.
	LoggedIn bool
	// Method names how, in a short lowercase word: claude.ai, an API key, bedrock. Never an
	// account, an email nor a key.
	Method string
}

// Start is how the server starts, which decides the environment it runs the program of a
// provider in.
type Start struct {
	// Path is the PATH the server starts with; empty for the PATH of the doctor, from whose shell
	// `remember serve` would start it.
	Path string
	// WithSession tells whether the session of the account starts the server, with what its
	// definition sets rather than the environment of a shell: none of the variables of the shell of
	// the doctor reach it, its credentials among them.
	WithSession bool
}

// Provider is a type of provider of language models whose program the server runs for its
// models, as the doctor sees it on the server's machine. Each type gives its own: no provider is
// known to the core.
type Provider interface {
	// Type is the type of provider the configuration names: claude-code.
	Type() string
	// Title names the program as people read it: Claude Code.
	Title() string
	// Command is the name of the program, which the PATH of the server must find: claude.
	Command() string
	// Find finds the program in the folders of path, a list as the PATH holds them, or in the PATH
	// of the doctor when path is empty, and reads its version: ErrNotInstalled when none of them
	// holds it.
	Find(ctx context.Context, path string) (Program, error)
	// FindInstalled finds the program where its installers put it, where the server looks when its
	// PATH misses it, and reads its version: ErrNotInstalled when it is in none of those places.
	FindInstalled(ctx context.Context) (Program, error)
	// Login tells whether the program can authenticate for the account that runs it, in the
	// environment the server started as start says runs it, without calling a model. It reads
	// nothing more of the account.
	Login(ctx context.Context, program Program, start Start) (Login, error)
}

// Embedder is a type of provider of the embedding whose files the server runs it on, as the doctor
// sees them on the server's machine. Each type gives its own: no provider is known to the core.
type Embedder interface {
	// Type is the type of provider the configuration names: onnx.
	Type() string
	// Verify tells, reading alone and fetching nothing, whether the server holds what model runs on:
	// an error that wraps download.ErrAbsent for a file not fetched yet, download.ErrChecksum for one
	// that differs from its pin, any other for a model it cannot run here.
	Verify(ctx context.Context, model string) error
}

// Ledger reads the attempts the runner of the work in the background keeps in the database of the
// server, beside the server and without changing them.
type Ledger interface {
	// SetAside returns the items set aside, of every work, the first set aside first.
	SetAside(ctx context.Context) ([]jobs.Attempts, error)
}
