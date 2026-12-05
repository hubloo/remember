package agent

import "time"

// Event is what the hook of a moment receives from the agent. A field the moment does not carry
// is empty.
type Event struct {
	Moment Moment
	// Name is the agent's own name of the event, which its answer repeats.
	Name      string
	SessionID string
	// TurnID identifies the turn the event belongs to, as Turn.ID does; empty when the agent gives
	// none. A message the user sends while the agent works joins the turn at work.
	TurnID string
	// Folder is the working folder of the session.
	Folder string
	// Transcript is the file the agent writes the conversation of the session in.
	Transcript string
	// Source is how the session started, at the start of a session; empty when the agent gives a
	// way Remember does not know.
	Source Source
	// Message is what the user wrote, for a message of the user.
	Message string
	// Tools are the tools of an action: one, or each of a batch the agent ran at once.
	Tools []string
	// Answer is the final answer of the agent as it gives it at the end of a turn; empty when it
	// gives none, and the transcript tells it.
	Answer string
	// Reason is why the session ended, at the end of a session; empty for a reason Remember does
	// not tell apart.
	Reason EndReason
}

// EndReason is why a session ended.
type EndReason string

const (
	// EndExited is a session the user left.
	EndExited EndReason = "exited"
	// EndCleared is a session the user cleared: what follows is a new session.
	EndCleared EndReason = "cleared"
)

// MaxEarlier is how many of the messages that started the turns before a turn the turn holds.
const MaxEarlier = 5

// Turn is what happened between a message that started a turn and the end of the turn, as the
// transcript of the session tells it. The turn a message of the user starts holds only its place,
// its message and what came before it.
type Turn struct {
	// ID identifies the turn: the identifier the agent gives the message that started it, which
	// the events of the turn carry (Event.TurnID). A turn the agent goes on with after its end
	// keeps its ID and its place, and the server keeps the first trace of a place.
	ID string
	// Index is the place of the turn in its session, 1 for the first, counting every turn since
	// the session began, across its resumes and compactions. A message takes a place once anything
	// of the agent follows it: a reply, an error of the API, the notice of an interruption. A
	// command that only ran in the agent, such as one that changed its model, takes none, nor a
	// message the user took back before the agent replied: the next message takes its place.
	Index int
	// Message is the message that started the turn: what the user wrote, or what the agent was told
	// when it started a turn on its own (a task of the background that ended).
	Message string
	// Previous is the message that started the turn before; empty for the first turn.
	Previous string
	// PreviousAnswer is the last answer of the agent before the message, which a short message
	// ("yes, do it") answers; empty for the first turn, or after a turn the agent ended on a tool.
	PreviousAnswer string
	// Earlier are the messages that started the turns before, oldest first: the last MaxEarlier at
	// most, Previous last. They tell what the session is about.
	Earlier []string
	// Actions are the tool calls of the agent, in the order it made them.
	Actions []Action
	// Answer is the final text of the agent.
	Answer string
	// Files are the files the agent changed with its tools, in the order it first changed them.
	Files      []string
	Start, End time.Time
}

// Action is a tool call of the agent and its result.
type Action struct {
	Tool string
	// Input is what the agent gave the tool, as JSON.
	Input string
	// Output is the text the tool gave back; empty when the transcript holds no result yet.
	Output string
	// Failed says whether the tool reported an error, or the user refused the call.
	Failed bool
}
