package agent

// Event is what the hook of a moment receives from the agent. A field the moment does not carry
// is empty.
type Event struct {
	Moment Moment
	// Name is the agent's own name of the event, which its answer repeats.
	Name      string
	SessionID string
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
}
