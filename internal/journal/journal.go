// Package journal owns the journal (docs/memory.md): the traces of the turns the machines send,
// pending until the writer turns each into one journal entry with the strong model, or finds its
// turn trivial; and the entries, what one turn did.
//
// Storing a trace makes or updates its session in the same unit of work, through Sessions, which
// internal/session implements: session/sqlite gives Fx the store.Repository[Sessions]. The entries
// are a kind of record: the journal gives internal/records their records.Keeper (records.AsKeeper),
// and writes the document of each entry in the index through search.Documents, bound to the unit
// of work that writes it. journal/sqlite implements Traces and Entries.
//
// Its work in the background, `journal.write`, is the writer: the oldest pending traces
// (Traces.Due), each run writing the entry of one (Writer.Write).
package journal

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
)

var (
	// ErrInvalidTrace is returned for a trace that is not valid as it is, which no version of the
	// server would take: the machine drops it.
	ErrInvalidTrace = errors.New("INVALID_TRACE")
	// ErrUnknownAgent is returned for a trace of an agent the server does not know: neither taken
	// nor refused, since a newer server may take it.
	ErrUnknownAgent = errors.New("UNKNOWN_AGENT")
	// ErrTraceNotFound is returned for a pending trace the person does not hold: journaled, found
	// trivial, or never received.
	ErrTraceNotFound = errors.New("TRACE_NOT_FOUND")
)

// ClaudeCode is the agent Remember plugs into, as it names it.
const ClaudeCode = "claude-code"

// Agents returns the agents whose turns the server takes.
func Agents() []string {
	return []string{ClaudeCode}
}

// Action is one call of a tool by the agent, trimmed by its machine.
type Action struct {
	// Tool is the tool, as the agent names it: Bash, Edit, Read.
	Tool string
	// Input is what the agent gave the tool, as text.
	Input string
	// Output is what the tool answered, as text.
	Output string
	// Failed tells whether the tool failed or was refused.
	Failed bool
}

// Trace is one turn of a session as its machine sent it, secrets already removed: kept pending
// until its entry is written, never logged.
type Trace struct {
	// Session is the session of the turn.
	Session records.SessionKey
	// Turn is the place of the turn in its session, from 1, across its resumes.
	Turn int
	// Project is the project the session works in; the zero Project for none.
	Project project.Project
	// StartedAt is when the user sent the message.
	StartedAt time.Time
	// EndedAt is when the agent answered last: the date of the entry.
	EndedAt time.Time
	// UserMessage is the message of the user that opened the turn.
	UserMessage string
	// PreviousMessage is the last answer of the agent before the message; empty for the first turn.
	PreviousMessage string
	// Actions is what the agent did, in order.
	Actions []Action
	// Answer is the last answer of the agent, which ended the turn.
	Answer string
	// FilesTouched are the files the agent wrote or deleted, relative to the root of the project.
	FilesTouched []string
}

// Validate returns ErrUnknownAgent for a trace of an agent the server does not know, and
// ErrInvalidTrace for one that is not valid as it is: no session, a turn below 1, no end, or an
// end before its start.
func (t Trace) Validate() error {
	invalid := func(why string) error { return fmt.Errorf("%w: %s", ErrInvalidTrace, why) }
	switch {
	case strings.TrimSpace(t.Session.ID) == "":
		return invalid("the trace has no session")
	case t.Turn < 1:
		return invalid(fmt.Sprintf("the turn index %d is below 1", t.Turn))
	case t.EndedAt.IsZero():
		return invalid("the trace has no end")
	case !t.StartedAt.IsZero() && t.EndedAt.Before(t.StartedAt):
		return invalid("the trace ends before it starts")
	case !slices.Contains(Agents(), t.Session.Agent):
		return fmt.Errorf("%w: %q", ErrUnknownAgent, t.Session.Agent)
	}
	return nil
}

// Pending is a trace waiting for its entry.
type Pending struct {
	// ID is the row that holds it, not an id of the sequence of the records.
	ID int64
	// Machine is the machine that sent it.
	Machine int64
	// Trace is the trace.
	Trace Trace
}

// Entry is what one turn that is not trivial did.
type Entry struct {
	// ID is its id in the sequence of the records; 0 for an entry not written yet.
	ID int64
	// Session is the session of its turn.
	Session records.SessionKey
	// Turn is the place of its turn in the session; 0 for an entry restored without it.
	Turn int
	// Machine is the machine of its turn; 0 for an entry restored without it.
	Machine int64
	// Project is the project of its session; the zero Project for none.
	Project project.Project
	// Genre is what it records.
	Genre records.Genre
	// Line is what happened, in one sentence of 25 words at most.
	Line string
	// Why is why, in one sentence.
	Why string
	// Files are the files it is about, among those the turn touched.
	Files []string
	// CreatedAt is when its turn ended.
	CreatedAt time.Time
}

// Turn is a turn a session received, as storing its trace records it in the session.
type Turn struct {
	// Session is the session of the turn.
	Session records.SessionKey
	// Index is the place of the turn in its session.
	Index int
	// Machine is the machine that sent it.
	Machine int64
	// Project is the project of the turn.
	Project project.Project
	// ReceivedAt is when the server received it.
	ReceivedAt time.Time
}

// Sessions is what storing a trace needs of the sessions, in its unit of work: internal/session
// implements it (session.Sessions).
type Sessions interface {
	// Receive records that the session of turn received it: it makes the session at its first
	// turn, with the machine and the project of that turn, and moves its last turn and its turns
	// received. It returns false, and changes nothing, when the session received that turn or a
	// later one already: its trace is held, pending or journaled.
	Receive(ctx context.Context, person int64, turn Turn) (bool, error)
}

// Traces keeps the pending traces, in the unit of work it is bound to. Every method but Due is
// scoped to the person.
type Traces interface {
	// Add keeps t, which machine sent, as pending, and returns the row that holds it; unique on
	// the person, the session and the turn.
	Add(ctx context.Context, person, machine int64, t Trace) (int64, error)
	// Get returns the pending trace id; ErrTraceNotFound when the person holds none.
	Get(ctx context.Context, person, id int64) (Pending, error)
	// Delete deletes the pending trace id, once its entry is written or its turn found trivial;
	// ErrTraceNotFound when the person holds none, deleted already by another run.
	Delete(ctx context.Context, person, id int64) error
	// Pending returns how many traces of the session are pending, those set aside by the work in
	// the background left out: the end of the session waits until there are none.
	Pending(ctx context.Context, person int64, session records.SessionKey) (int, error)
	// Due returns the oldest pending traces of every person, limit at most, those set aside left
	// out: their person and their row alone.
	Due(ctx context.Context, limit int) ([]records.Job, error)
}

// Entries keeps the journal entries, in the unit of work it is bound to. Every method is scoped to
// the person; the caller writes the document of an entry it writes, in the same unit of work.
type Entries interface {
	// Add writes e and returns its id, which it takes from the sequence of the records
	// (store.KindJournalEntry); records.ErrIDGiven for an entry that comes with one.
	Add(ctx context.Context, person int64, e Entry) (int64, error)
	// Get returns the entries of ids, in any order; it leaves out the ids of no entry of the
	// person.
	Get(ctx context.Context, person int64, ids []int64) ([]Entry, error)
	// OfTurns returns the entries of the turns of the session above after and up to upTo, in the
	// order of their turns: those the end of a session covers.
	OfTurns(ctx context.Context, person int64, session records.SessionKey, after, upTo int) ([]Entry, error)
	// OfSessions returns the ids of the entries of sessions.
	OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error)
	// Find returns the id of the entry of the project key, the date and the line, which a restore
	// does not write again; false for none.
	Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, line string) (int64, bool, error)
	// Update replaces the line and the why of the entry e.ID by those of e: a rewrite.
	// records.ErrNotFound for no entry of the person.
	Update(ctx context.Context, person int64, e Entry) error
	// Delete deletes the entry id; records.ErrNotFound for no entry of the person.
	Delete(ctx context.Context, person, id int64) error
}

// Journal takes the traces the machines send.
type Journal interface {
	// Store keeps t, which machine sent for person, pending, in one unit of work that records its
	// turn in its session (Sessions.Receive): kept when it returns nil, the answer waiting for the
	// commit. A trace the session received already, pending or journaled, changes nothing and
	// returns nil. ErrUnknownAgent and ErrInvalidTrace as Trace.Validate.
	Store(ctx context.Context, person, machine int64, t Trace) error
}

// Writer writes the journal: the run of the work `journal.write`.
type Writer interface {
	// Write asks the strong model for the entry of the pending trace id (the journal writer
	// prompt), then, in one unit of work, writes the entry and its document, and deletes the
	// trace; a trivial turn only deletes its trace. ErrTraceNotFound for a trace no longer
	// pending.
	Write(ctx context.Context, person, id int64) error
}
