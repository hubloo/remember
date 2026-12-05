package agent

import (
	"context"
	"errors"
	"io"
)

// ErrNoContext is returned for added context at a moment whose hook the agent reads no answer from
// (Moment.TakesContext).
var ErrNoContext = errors.New("NO_CONTEXT")

// Agent is a coding agent Remember plugs into: it reads what the agent gives the hooks of Remember,
// and answers in the agent's own format.
//
// A hook never fails the agent: an input the agent may write tomorrow, with fields Remember does
// not know, reads as well as today's, and an event of the agent Remember does not know is no event.
type Agent interface {
	// Name is the name the command line knows the agent by: claude-code.
	Name() string
	// Parse reads the input of the hook of a moment. It is false, without error, when the input is an
	// event of the agent that is not one of the moment, or one Remember does not follow (an action of
	// a sub-agent); it fails on an input that is not one of the agent's.
	Parse(ctx context.Context, moment Moment, r io.Reader) (Event, bool, error)
	// Answer writes the answer of the hook of an event that gives the agent added context: the recap
	// at the start of a session, the recall after an action. Empty context writes nothing; context at
	// a moment that takes none is refused with ErrNoContext.
	Answer(ctx context.Context, w io.Writer, event Event, added string) error
}

// Folders are where an agent finds its settings.
type Folders struct {
	// Home is the home folder of the user, where the agent keeps its settings.
	Home string
}

// New makes the Agent of one coding agent, its settings in folders.
type New func(folders Folders) Agent
