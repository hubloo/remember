package agent

import (
	"context"
	"errors"
	"io"
)

var (
	// ErrNoContext is returned for added context at a moment whose hook the agent reads no answer
	// from (Moment.TakesContext).
	ErrNoContext = errors.New("NO_CONTEXT")
	// ErrNoTurn is returned for a transcript that holds no turn.
	ErrNoTurn = errors.New("NO_TURN")
)

// Agent is a coding agent Remember plugs into: it reads what the agent gives the hooks of Remember,
// answers in the agent's own format, and reads the turns of its transcripts.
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
	// LastTurn reads the last turn of the transcript of an event at the end of a turn: from the last
	// message that started a turn, leaving out the results of tools, the summaries of a compaction
	// and the work of sub-agents. The answer the event carries wins over the transcript's, which
	// the agent may not have written yet. A transcript without any turn is ErrNoTurn.
	LastTurn(ctx context.Context, event Event) (Turn, error)
}

// Folders are where an agent finds its settings.
type Folders struct {
	// Home is the home folder of the user, where the agent keeps its settings.
	Home string
}

// New makes the Agent of one coding agent, its settings in folders.
type New func(folders Folders) Agent
