// Package agent is what Remember knows of the coding agents it plugs into, in its own vocabulary:
// the moments of a session its hooks follow, the event a hook receives, the added context a hook
// gives back, and the turn the agent leaves in its transcript. Each agent has an implementation of
// Agent in a package named after it, which reads and writes the agent's own formats and installs
// Remember in its settings.
package agent

import (
	"errors"
	"fmt"
)

// ErrUnknownMoment is returned for a moment Remember has no hook for.
var ErrUnknownMoment = errors.New("UNKNOWN_MOMENT")

// Moment is a moment of a session at which the agent runs a hook of Remember, named as the
// command line knows it: remember hook <moment>.
type Moment string

const (
	// MomentSessionStart is the start of a session, when the hook prints the recap of the project.
	MomentSessionStart Moment = "session-start"
	// MomentUserMessage is a message of the user, which the hook sends for recall.
	MomentUserMessage Moment = "user-message"
	// MomentAction is an action of the agent, after which the hook delivers the recall of the turn
	// once it is ready.
	MomentAction Moment = "action"
	// MomentTurnEnd is the end of a turn, when the hook queues the trace of the turn.
	MomentTurnEnd Moment = "turn-end"
	// MomentSessionEnd is the end of a session, which the hook tells the server.
	MomentSessionEnd Moment = "session-end"
)

// Moments returns every moment, in the order they happen in a session.
func Moments() []Moment {
	return []Moment{MomentSessionStart, MomentUserMessage, MomentAction, MomentTurnEnd, MomentSessionEnd}
}

// ParseMoment reads a moment by its name.
func ParseMoment(name string) (Moment, error) {
	for _, moment := range Moments() {
		if string(moment) == name {
			return moment, nil
		}
	}
	return "", fmt.Errorf("%w: %q", ErrUnknownMoment, name)
}

// TakesContext says whether the agent reads added context from the hook of the moment: at the
// start of a session, at a message of the user and after an action. The hooks of the end of a turn
// and of a session never answer, since the agent would read an answer as more work to do.
func (m Moment) TakesContext() bool {
	switch m {
	case MomentSessionStart, MomentUserMessage, MomentAction:
		return true
	case MomentTurnEnd, MomentSessionEnd:
		return false
	default:
		return false
	}
}

// Source is how a session started.
type Source string

const (
	// SourceStartup is a new session.
	SourceStartup Source = "startup"
	// SourceResume is a session that goes on from an earlier one, whose conversation it holds.
	SourceResume Source = "resume"
	// SourceClear is a session that starts again from nothing after the user cleared it.
	SourceClear Source = "clear"
	// SourceCompact is a session that goes on after the agent compacted its conversation.
	SourceCompact Source = "compact"
)
