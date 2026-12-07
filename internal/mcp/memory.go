// Package mcp serves the memory to one session of an agent through the Model Context Protocol:
// `remember mcp` lives as long as the session, keeps nothing, and answers the three tools of the
// agent, search, get and remember, by calling the memory the server keeps.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/project"
)

var (
	// ErrUnreachable is returned when the server could not be reached: nothing was read, written
	// or forgotten.
	ErrUnreachable = errors.New("UNREACHABLE")
	// ErrNotFound is returned for an identifier that names nothing the memory of the person holds.
	ErrNotFound = errors.New("NOT_FOUND")
	// ErrUnknownProject is returned by a search in a named project the memory does not know.
	ErrUnknownProject = errors.New("UNKNOWN_PROJECT")
)

// NotAFactError is returned for a fact that replaces an identifier the memory of the person holds as
// something else than a fact: only a fact can be replaced, and nothing was written.
type NotAFactError struct {
	// Kind is what the identifier names, as Item.Kind reads it: "entry", "summary", "thread"; empty
	// for a kind the tools do not know, of a newer server.
	Kind string
}

func (e *NotAFactError) Error() string {
	return fmt.Sprintf("the id names a record of kind %q, not a fact", e.Kind)
}

// AllProjects is the In of a query that searches every project.
const AllProjects = "all"

// ID names one thing the memory holds: a journal entry, a session summary, a thread, a fact. One
// sequence numbers them all, so that an identifier needs no kind.
type ID int64

// Level is how widely something the memory holds applies.
type Level int

const (
	// LevelProject applies to one project.
	LevelProject Level = iota
	// LevelOrganization applies to every project of an organization.
	LevelOrganization
	// LevelUser applies to the user wherever they work.
	LevelUser
)

// Place is where something the memory holds applies.
type Place struct {
	Level Level
	// Name is the project, or the organization; empty for the user.
	Name string
}

// Item is what the memory holds under an identifier, as the head of a search line or of an entry.
type Item struct {
	ID ID
	// Kind is what the identifier names, as the agent reads it: "entry", "summary", "thread",
	// "fact".
	Kind  string
	Place Place
	// Date is when it was written, in the local time of the machine: the agent reads its day.
	Date time.Time
}

// Query is a search of the memory by the session of a project.
type Query struct {
	// Text is what the agent looks for, in its own words.
	Text string
	// Project is the project of the session, possibly one the memory does not know yet, or none.
	// The user and the organization of the project are always searched.
	Project project.Project
	// In is the project searched: empty for Project, the name of another one, or AllProjects.
	In string
	// Limit is the most hits the answer holds.
	Limit int
}

// Hit is one thing a search found.
type Hit struct {
	Item
	// Line says in one line what it holds. The tools cut a longer line at 200 runes, ending in "…".
	Line string
}

// Entry is the full text of what the memory holds under an identifier.
type Entry struct {
	Item
	Text string
	// Why is why a fact is worth remembering, when the memory gives it apart from Text; empty for
	// the other kinds.
	Why string
	// ReplacedBy is the fact that replaced this one, which no longer holds; zero while it holds.
	ReplacedBy ID
}

// Fact is a statement the agent asks the memory to keep. The agent never gives its level: the
// server places it, from what the statement says.
type Fact struct {
	Statement string
	// Why is what the statement prevents or explains.
	Why string
	// Replaces is the fact the statement corrects, which stops holding; zero for none.
	Replaces ID
	// Project is the project of the session that learned it, or none.
	Project project.Project
}

// Remembered is what the memory did with a fact.
type Remembered struct {
	// ID is the fact that holds now: the new one, or the one that already said the same.
	ID ID
	// Known is set when the memory already held the statement under ID and wrote nothing new.
	Known bool
	// Replaced is the fact that stopped holding; zero for none.
	Replaced ID
}

// Memory is the memory of the person, as the server keeps it, which the tools read and write. Its
// implementation is the client of the server.
//
// A Memory is safe for concurrent use: the tools of a session run their calls in parallel. Each
// call ends within a bound the implementation sets, or when ctx ends, whichever comes first: the
// tools set no deadline of their own, and the agent waits on them. A call fails with ErrUnreachable
// only when nothing reached the server, so that the tools can tell the agent that nothing was
// read, written or forgotten; any other failure may have happened after the server did its work.
// An error says what failed, never what was asked nor what was answered: the tools log it.
type Memory interface {
	// Search returns what the memory holds about the query, the best first, at most its Limit
	// hits. A Project the memory does not know yet is searched as one that holds nothing, its user
	// and organization still searched: only an In that names a project the memory does not know
	// fails, with ErrUnknownProject.
	Search(ctx context.Context, query Query) ([]Hit, error)
	// Projects returns the projects the memory knows, each as an In of Search takes it: its name,
	// or its key when several projects share the name; none while the memory knows no project.
	Projects(ctx context.Context) ([]string, error)
	// Get returns the entries of the identifiers, in any order, leaving out those that name
	// nothing the memory holds.
	Get(ctx context.Context, ids []ID) ([]Entry, error)
	// Remember keeps a fact and says what it did. A fact that replaces an identifier that names
	// nothing fails with ErrNotFound, one that names something else than a fact with a
	// *NotAFactError, and nothing is written.
	Remember(ctx context.Context, fact Fact) (Remembered, error)
	// Forget deletes for real what the memory holds under an identifier. An identifier that names
	// nothing fails with ErrNotFound, and nothing is forgotten.
	Forget(ctx context.Context, id ID) error
}
