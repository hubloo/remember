package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
)

var (
	// ErrNoContext is returned for added context at a moment whose hook the agent reads no answer
	// from (Moment.TakesContext).
	ErrNoContext = errors.New("NO_CONTEXT")
	// ErrNoTurn is returned for a transcript that holds no turn.
	ErrNoTurn = errors.New("NO_TURN")
	// ErrInvalidSettings is returned for a file of settings of the agent that is not what the agent
	// writes there, which Setup and Remove leave as it is.
	ErrInvalidSettings = errors.New("INVALID_SETTINGS")
	// ErrInvalidProgram is returned for a path of the program that is not absolute: the agent runs
	// the hooks from the folder of each session.
	ErrInvalidProgram = errors.New("INVALID_PROGRAM")
	// ErrNoState is returned by Setup without a folder to keep what it changes in (Folders.State):
	// it writes nothing it could not put back.
	ErrNoState = errors.New("NO_STATE")
	// ErrAgentNotFound is returned when the program of the agent, which Setup and Remove run to
	// change its configuration, is not found; the error names the version Remember needs.
	ErrAgentNotFound = errors.New("AGENT_NOT_FOUND")
	// ErrAgentTooOld is returned by Setup for an agent older than the version whose hooks
	// Remember needs; the error names that version.
	ErrAgentTooOld = errors.New("AGENT_TOO_OLD")
)

// Agent is a coding agent Remember plugs into: it reads what the agent gives the hooks of Remember,
// answers in the agent's own format, reads the turns of its transcripts, and installs Remember in
// its settings.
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
	// LastTurn reads the last turn of the session of an event from its transcript. At the end of a
	// turn or of a session, it is the last turn the transcript holds: from the last message that
	// took a place (Turn.Index), leaving out the results of tools, the summaries of a compaction
	// and the work of sub-agents, with its place and what came before it; its place at the end of
	// a session is the number of turns of the session. The answer the event carries wins over the
	// transcript's, which the agent may not have written yet, and a transcript without any turn,
	// or a session without a transcript, is ErrNoTurn. At a message of the user, it is the turn
	// the message starts: its place, its message and what came before it, the first turn of a
	// session without a transcript yet.
	LastTurn(ctx context.Context, event Event) (Turn, error)
	// Setup installs Remember in the settings of the user: each hook as `<program> hook <moment>`,
	// the MCP server as `<program> mcp`, and the agent's own memory off. It keeps everything else in
	// the files and their order; running it again changes nothing. An agent that is not found is
	// ErrAgentNotFound, one older than Remember needs ErrAgentTooOld, and nothing changes then.
	Setup(ctx context.Context, options SetupOptions) (Change, error)
	// Remove puts back what Setup changed, and only that; running it again changes nothing.
	Remove(ctx context.Context) (Change, error)
	// Status tells how Remember stands in the settings of the user, as the doctor asks: the hooks
	// Setup installs that are missing, whether its MCP server is registered and the agent's own
	// memory off, and the programs of Remember they run. It reads alone: it writes nothing and runs
	// nothing.
	Status(ctx context.Context) (Status, error)
	// Plug returns what a host that starts the sessions of the agent itself gives one session for
	// Remember to run in it, in place of Setup: the hooks and the MCP server Setup installs, as
	// Setup writes them, and the agent's own memory off. It tells whether the settings of the user
	// run Remember already, as Status reads them. It reads alone: it writes nothing and runs
	// nothing.
	Plug(ctx context.Context, options PlugOptions) (Plug, error)
}

// Folders are where an agent finds its settings and keeps what Setup changed in them.
type Folders struct {
	// Home is the home folder of the user, where the agent keeps its settings.
	Home string
	// Config is the folder the user moved the settings of the agent to, as config.Agents reads it
	// (CLAUDE_CONFIG_DIR for Claude Code); empty for the agent's own place in Home.
	Config string
	// State is a folder of Remember, where an agent keeps what Setup changed for Remove to put it
	// back.
	State string
}

// New makes the Agent of one coding agent, its settings in folders.
type New func(folders Folders) Agent

// SetupOptions are what Setup installs.
type SetupOptions struct {
	// Program is the absolute path of the remember program the hooks and the MCP server run.
	Program string
}

// Change says what Setup or Remove did.
type Change struct {
	// Files are the files of settings it changed, itself or through the program of the agent; none
	// when they already were as it wants them.
	Files []string
	// Left are the settings of the agent's own memory that Remove, finding Remember without the
	// record of what Setup changed, leaves as Setup sets them: nothing says what they were before.
	// None when Remove has the record.
	Left []string
}

// Changed says whether it wrote any file.
func (c Change) Changed() bool {
	return len(c.Files) > 0
}

// Status is how Remember stands in the settings of an agent.
type Status struct {
	// Missing are the events of the agent, in its own names, at which Setup installs a hook of
	// Remember that is not there: none once Setup ran.
	Missing []string
	// Outdated says whether a hook of Remember is there other than as Setup installs it: one an
	// older Setup installed, which the agent may wait for longer, or one at an event Setup no longer
	// uses. Setup run again brings them up to date.
	Outdated bool
	// Server says whether the MCP server of Remember is registered.
	Server bool
	// MemoryOff says whether the settings of the user turn the agent's own memory off as Setup turns
	// it off: whatever the environment a session starts with.
	MemoryOff bool
	// MemoryOutdated says whether the settings of the user turn the agent's own memory off only as
	// an older Setup turned it off, which the environment a session starts with can turn back on.
	// Setup run again turns it off whatever that environment.
	MemoryOutdated bool
	// Programs are the programs of Remember the hooks and the MCP server run, sorted, each once: more
	// than one is a program that moved since Setup.
	Programs []string
	// Files are the files of settings it read.
	Files []string
}

// SetUp says whether Remember is set up in full: every hook as Setup installs it, the MCP server
// and the memory off, all running one program.
func (s Status) SetUp() bool {
	return len(s.Missing) == 0 && !s.Outdated && s.Server && s.MemoryOff && len(s.Programs) == 1
}

// Runs says whether the settings run Remember at all: a hook of it, or its MCP server.
func (s Status) Runs() bool {
	return len(s.Programs) > 0
}

// PlugOptions are what Plug gives.
type PlugOptions struct {
	// Program is the absolute path of the remember program the hooks and the MCP server run.
	Program string
}

// Plug is what a host gives one session of an agent for Remember to run in it, in the agent's own
// formats. The commands run Program and name no home folder of Remember: the host sets
// REMEMBER_HOME in the environment of the session, which the hooks and the MCP server inherit.
type Plug struct {
	// Present says whether the settings of the user run Remember already (Status.Runs): the host
	// then gives the session Env alone, since the hooks and the MCP server would run twice.
	Present bool
	// Hooks are the hooks of Remember, as the settings of the agent hold them.
	Hooks json.RawMessage
	// Servers are the MCP servers of Remember by their name, as the agent reads them.
	Servers json.RawMessage
	// Env are the variables of the environment the session gets: the agent's own memory off.
	Env map[string]string
	// Minimum is the oldest version of the agent whose sessions run the plug, as the agent writes
	// its versions: the oldest Setup installs Remember in.
	Minimum string
}
