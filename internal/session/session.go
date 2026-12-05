// Package session owns the sessions (docs/memory.md): each named by its person, its agent and the
// identifier its agent gives it, made at its first turn; and their end, asked by the end hook of
// the agent or by the silence of the session, which writes its summary, the threads it left
// undone, and the facts it taught as drafts of internal/knowledge.
//
// Sessions implements journal.Sessions, the turn a trace records in the unit of work that stores
// it: session/sqlite gives Fx the store.Repository[journal.Sessions] as well as its own. The end
// reads the entries of the turns it covers through journal.Entries, waits for the pending traces
// through journal.Traces, and adds its facts through knowledge.Drafts, all bound to its unit of
// work. The summaries and the threads are two kinds of records: session gives internal/records a
// records.Keeper for each (records.AsKeeper), and writes the document of each through
// search.Documents, bound to the unit of work that writes it. session/sqlite implements Sessions,
// Summaries and Threads.
//
// Its work in the background, `session.end`, is the ends due: the sessions an end was asked for
// or that have been silent for Silence (Sessions.Due, the timer of the silence), each run writing
// the end of one (Ender.End).
package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
)

var (
	// ErrSessionNotFound is returned for a session the person does not have.
	ErrSessionNotFound = errors.New("SESSION_NOT_FOUND")
	// ErrInvalidEnd is returned for the end of a session that is not valid as it is.
	ErrInvalidEnd = errors.New("INVALID_SESSION_END")
)

// Silence is how long a session may receive no turn before the server ends it.
const Silence = 2 * time.Hour

// WorkName is the name of the work in the background that ends the sessions, under which the
// runner keeps the failures of each end by the key of its records.Job.
const WorkName = "session.end"

// Session is a session of a person, as the server keeps it.
type Session struct {
	// ID is the row that holds it, which names its end as a work; not an id of the sequence of
	// the records, and never shown to the agent.
	ID int64
	// Key names it.
	Key records.SessionKey
	// Machine is the machine that sent its first turn.
	Machine int64
	// Project is the project of its first turn; the zero Project for none.
	Project project.Project
	// First is when the server received its first turn.
	First time.Time
	// Last is when the server received its last turn.
	Last time.Time
	// TurnsReceived is the highest turn index the server received.
	TurnsReceived int
	// TurnsEnded is the turns its last end covered; 0 before its first end.
	TurnsEnded int
	// EndAsked is the turn count of the last end its agent asked for, until its end is written;
	// 0 for none.
	EndAsked int
}

// EndDue tells whether the end of s is due at now: it received a turn above its turns ended, and an
// end was asked or its last turn is Silence old. The pending traces of s still hold it back.
func (s Session) EndDue(now time.Time) bool {
	return s.TurnsReceived > s.TurnsEnded && (s.EndAsked > 0 || !now.Before(s.Last.Add(Silence)))
}

// EndCovers returns the turns the end of s covers: up to the larger of the end asked and the turns
// received, which become its turns ended.
func (s Session) EndCovers() int {
	return max(s.EndAsked, s.TurnsReceived)
}

// Summary is what a session did, written at each of its ends.
type Summary struct {
	// ID is its id in the sequence of the records; 0 for a summary not written yet.
	ID int64
	// Session is the session it sums up.
	Session records.SessionKey
	// Machine is the machine of the session; 0 for a summary restored without it.
	Machine int64
	// Project is the project of the session; the zero Project for none.
	Project project.Project
	// Text is what the session did, in two to four sentences.
	Text string
	// CreatedAt is when the end was written.
	CreatedAt time.Time
}

// Thread is what a session left undone on one subject, open until a later session of the same
// project closes it.
type Thread struct {
	// ID is its id in the sequence of the records; 0 for a thread not written yet.
	ID int64
	// Session is the session that left it.
	Session records.SessionKey
	// Machine is the machine of that session; 0 for a thread restored without it.
	Machine int64
	// Project is the project of that session; the zero Project for none.
	Project project.Project
	// Subject is what it is about.
	Subject string
	// Text is what is left to do.
	Text string
	// CreatedAt is when the end that left it was written.
	CreatedAt time.Time
	// Closed tells whether a later session closed it.
	Closed bool
	// ClosedBy is the session that closed it; zero while it is open.
	ClosedBy records.SessionKey
}

// End is the end of a session its agent asked for.
type End struct {
	// Session is the session that ended.
	Session records.SessionKey
	// TurnCount is the last turn index of the session.
	TurnCount int
}

// Validate returns ErrInvalidEnd for an end without its session or its turn count.
func (e End) Validate() error {
	switch {
	case strings.TrimSpace(e.Session.ID) == "":
		return fmt.Errorf("%w: the end has no session", ErrInvalidEnd)
	case e.TurnCount < 1:
		return fmt.Errorf("%w: the turn count %d is below 1", ErrInvalidEnd, e.TurnCount)
	}
	return nil
}

// Sessions keeps the sessions, in the unit of work it is bound to. Every method but Due is scoped
// to the person.
type Sessions interface {
	journal.Sessions
	// Get returns the session id; ErrSessionNotFound when the person has none.
	Get(ctx context.Context, person, id int64) (Session, error)
	// Find returns the session key names; ErrSessionNotFound when the person has none.
	Find(ctx context.Context, person int64, key records.SessionKey) (Session, error)
	// AskEnd raises the end asked of the session key to turnCount, and never lowers it: an end
	// asked late for fewer turns keeps the later one. False, and nothing changed, for a session
	// the server received no turn of.
	AskEnd(ctx context.Context, person int64, key records.SessionKey, turnCount int) (bool, error)
	// Ended sets the turns ended of the session id to turns, and clears its end asked when turns
	// covers it.
	Ended(ctx context.Context, person, id int64, turns int) error
	// Due returns the sessions of every person whose end is due at now (Session.EndDue), limit at
	// most, those set aside by the work in the background left out: their person and their row
	// alone.
	Due(ctx context.Context, now time.Time, limit int) ([]records.Job, error)
}

// Summaries keeps the summaries, in the unit of work it is bound to. Every method is scoped to the
// person; the caller writes the document of a summary it writes, in the same unit of work.
type Summaries interface {
	// Add writes s and returns its id, which it takes from the sequence of the records
	// (store.KindSessionSummary); records.ErrIDGiven for a summary that comes with one.
	Add(ctx context.Context, person int64, s Summary) (int64, error)
	// Get returns the summaries of ids, in any order; it leaves out the ids of no summary of the
	// person.
	Get(ctx context.Context, person int64, ids []int64) ([]Summary, error)
	// Latest returns the latest summary of the session key; false for none.
	Latest(ctx context.Context, person int64, key records.SessionKey) (Summary, bool, error)
	// OfSessions returns the ids of the summaries of sessions.
	OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error)
	// Find returns the id of the summary of the project key, the date and the text, which a
	// restore does not write again; false for none.
	Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, text string) (int64, bool, error)
	// Update replaces the text of the summary s.ID by that of s: a rewrite. records.ErrNotFound
	// for no summary of the person.
	Update(ctx context.Context, person int64, s Summary) error
	// Delete deletes the summary id; records.ErrNotFound for no summary of the person.
	Delete(ctx context.Context, person, id int64) error
}

// Threads keeps the threads, in the unit of work it is bound to. Every method is scoped to the
// person; the caller writes the document of a thread it writes or closes, in the same unit of
// work.
type Threads interface {
	// Add writes t and returns its id, which it takes from the sequence of the records
	// (store.KindThread); records.ErrIDGiven for a thread that comes with one.
	Add(ctx context.Context, person int64, t Thread) (int64, error)
	// Get returns the threads of ids, in any order; it leaves out the ids of no thread of the
	// person.
	Get(ctx context.Context, person int64, ids []int64) ([]Thread, error)
	// Open returns the open threads of the project key, empty for those written outside any
	// project, written at or after since, the most recent first, limit at most; a zero since or a
	// zero limit leaves none out.
	Open(ctx context.Context, person int64, projectKey string, since time.Time, limit int) ([]Thread, error)
	// Close closes the threads ids, closed by the session by; an id of no open thread of the
	// person changes nothing.
	Close(ctx context.Context, person int64, ids []int64, by records.SessionKey) error
	// OfSessions returns the ids of the threads sessions left.
	OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error)
	// Find returns the id of the thread of the project key, the date and the text, which a
	// restore does not write again; false for none.
	Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, text string) (int64, bool, error)
	// Update replaces the subject and the text of the thread t.ID by those of t: a rewrite.
	// records.ErrNotFound for no thread of the person.
	Update(ctx context.Context, person int64, t Thread) error
	// Delete deletes the thread id; records.ErrNotFound for no thread of the person.
	Delete(ctx context.Context, person, id int64) error
}

// Ender ends the sessions.
type Ender interface {
	// AskEnd records the end e its agent asked for: the end becomes due. A session the server
	// received no turn of, or whose turns its last end covered already, changes nothing.
	// ErrInvalidEnd as End.Validate.
	AskEnd(ctx context.Context, person int64, e End) error
	// End writes the end of the session id, the run of the work `session.end`, when it is due and
	// no trace of it is pending; otherwise it changes nothing. The strong model reads the entries of
	// the turns it covers, the latest summary of the session and the open threads of its project
	// (the session end prompt); then one unit of work writes the summary, closes the threads the
	// model named, writes the threads left, adds the facts found as drafts, and sets the turns
	// ended (Session.EndCovers). An end with no entry to cover calls no model, and sets the turns
	// ended alone. An end too long for the model at once covers the turns of the first half of its
	// entries, then of a half of those, until the model reads them; the session stays due for the
	// rest. ErrSessionNotFound for a session the person does not have.
	End(ctx context.Context, person, id int64) error
}
