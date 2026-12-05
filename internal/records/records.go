// Package records holds what the four kinds of records the agent sees share (docs/memory.md): the
// journal entries of internal/journal, the session summaries and the threads of internal/session,
// the facts of internal/knowledge. It names their levels, genres, natures, origins and states, the
// place of a fact, the session a record came from; it reads any record by its id whatever its kind
// (`get`), and restores records of every kind (the restore of the administration), dispatching on
// the kind store.IDs keeps of each id.
//
// It imports no domain: each domain that keeps a kind implements Keeper for it, bound to a unit of
// work, and gives it to Fx with AsKeeper: internal/journal for the entries, internal/session for the
// summaries and for the threads, internal/knowledge for the facts. Records and the forgetting of
// internal/knowledge reach every kind through Keepers. It provides no work in the background.
package records

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/store"
)

var (
	// ErrNotFound is returned for an id the memory of the person does not hold as a record of the
	// kind asked: never given, forgotten, or someone else's, alike.
	ErrNotFound = errors.New("RECORD_NOT_FOUND")
	// ErrIDGiven is returned by a repository asked to write a new record that comes with an id: the
	// repository gives it, so that a caller never probes the ids of another person.
	ErrIDGiven = errors.New("RECORD_ID_GIVEN")
	// ErrInvalidRestore is returned for a record to restore that is not valid as it is; its message
	// says why.
	ErrInvalidRestore = errors.New("INVALID_RESTORE")
	// ErrInvalidJob is returned for the key of a job that names none.
	ErrInvalidJob = errors.New("INVALID_JOB")
	// ErrTooMany is returned for a get of more than GetLimit ids, or a restore of more than
	// RestoreLimit records, refused whole.
	ErrTooMany = errors.New("TOO_MANY_RECORDS")
)

const (
	// GetLimit is the most ids one get reads (docs/api.md).
	GetLimit = 50
	// RestoreLimit is the most records one restore writes (docs/api.md), so that its unit of work
	// holds the write lock a short while.
	RestoreLimit = 500
)

// SessionKey names a session of a person: the agent it runs in, as Remember names it
// (claude-code), and the identifier its agent gives it. Its zero value is no session: a fact, or a
// record restored without its session.
type SessionKey struct {
	// Agent is the agent the session runs in.
	Agent string
	// ID is the identifier the agent gives the session.
	ID string
}

// IsZero tells whether k names no session.
func (k SessionKey) IsZero() bool {
	return k == SessionKey{}
}

// Place is where a fact holds: its level and, for the organization and project levels, the key of
// the organization or of the project. Two facts are in the same place when their places are equal.
type Place struct {
	// Level is how widely the fact holds.
	Level Level
	// Key is the organization (github.com/golang) or the project (github.com/golang/go) the fact
	// holds in; empty at the user level.
	Key string
}

// PlaceIn returns the place of a fact of level written in p: a fact written outside any project is
// of the user level, and a fact of the organization level in a project without an organization, a
// folder, is of the project level.
func PlaceIn(level Level, p project.Project) Place {
	switch {
	case p.IsZero() || level == LevelUser:
		return Place{Level: LevelUser}
	case level == LevelOrganization && p.Organization != "":
		return Place{Level: LevelOrganization, Key: p.Organization}
	default:
		return Place{Level: LevelProject, Key: p.Key}
	}
}

// Record is a record of the memory in full, as `get` reads it.
type Record struct {
	// ID is its id in the one sequence of store.IDs.
	ID int64
	// Kind is what it is.
	Kind store.Kind
	// Level is how widely it holds: the level of a fact; for the other kinds LevelProject, or
	// LevelUser for a record written outside any project.
	Level Level
	// Project is the project it was written in; the zero Project for none.
	Project project.Project
	// CreatedAt is when it was written: the end of its turn for an entry, the end of its session
	// for a summary or a thread.
	CreatedAt time.Time
	// Text is the record as the agent reads it, every field of its kind in it.
	Text string
	// State is where a fact stands; empty for the other kinds.
	State State
	// ReplacedBy is the id of the fact that replaced a replaced fact; 0 for the other records, and
	// when that fact was forgotten.
	ReplacedBy int64
}

// The names of the fields of text of the records, as the rewrite prompt reads and writes them.
const (
	// FieldLine is what an entry says happened.
	FieldLine = "line"
	// FieldWhy is why an entry happened, or why a fact holds.
	FieldWhy = "why"
	// FieldText is the text of a summary or of a thread.
	FieldText = "text"
	// FieldSubject is the subject of a thread.
	FieldSubject = "subject"
	// FieldStatement is the statement of a fact.
	FieldStatement = "statement"
)

// TextFields returns the names of the fields of text of a record of kind, in the order the rewrite
// prompt gives them; none for a kind the agent does not see.
func TextFields(kind store.Kind) []string {
	switch kind {
	case store.KindJournalEntry:
		return []string{FieldLine, FieldWhy}
	case store.KindSessionSummary:
		return []string{FieldText}
	case store.KindThread:
		return []string{FieldSubject, FieldText}
	case store.KindFact:
		return []string{FieldStatement, FieldWhy}
	default:
		return nil
	}
}

// Text is the text of a record, field by field: what forgetting a record keeps of it until the
// records it came from or produced are rewritten without it, and what that rewrite reads and
// writes.
type Text struct {
	// ID is the id of the record.
	ID int64
	// Kind is what it is.
	Kind store.Kind
	// Session is the session an entry, a summary or a thread came from; zero for a fact.
	Session SessionKey
	// Fields holds its fields of text by their names (TextFields).
	Fields map[string]string
}

// Restored is a record of a memory brought from elsewhere, with its original date: the fields
// every kind has, then those of its kind, which the other kinds leave empty.
type Restored struct {
	// Ref is a name of the caller's choice, unique within its restore, which ReplacedByRef of
	// another record of the same restore names; empty when none does.
	Ref string
	// Kind is what it is.
	Kind store.Kind
	// Project is the project it was written in; the zero Project for none.
	Project project.Project
	// Level is how widely a fact holds; ignored for the other kinds.
	Level Level
	// CreatedAt is when it was first written, which stays its date.
	CreatedAt time.Time
	// Text is the line of an entry, the text of a summary, the text of a thread, whose first
	// sentence becomes its subject, the statement of a fact.
	Text string
	// Session is the session an entry, a summary or a thread came from; zero when unknown.
	Session SessionKey
	// Genre is what an entry records.
	Genre Genre
	// Nature is what a fact tells.
	Nature Nature
	// Origin is how a fact was learned.
	Origin Origin
	// State is where a fact stands; StateActive when empty.
	State State
	// Why is why a fact holds, or why an entry happened; empty when unknown.
	Why string
	// ReplacedByRef is, for a replaced fact, the ref of the fact of the same restore that
	// replaced it; empty when unknown.
	ReplacedByRef string
	// ReplacedBy is the id of the fact that replaced it, which Records sets from ReplacedByRef
	// before a Keeper writes it; 0 for none.
	ReplacedBy int64
}

// Validate returns ErrInvalidRestore when r cannot be restored as it is: a kind the agent does not
// see, no date, no text, or a value its kind does not know. It reads r alone: whether its refs name
// records of the same restore is for Records to tell.
func (r Restored) Validate() error {
	invalid := func(why string) error { return fmt.Errorf("%w: %s", ErrInvalidRestore, why) }
	switch {
	case !r.Kind.Known():
		return invalid(fmt.Sprintf("the kind %q is not one of a record", r.Kind))
	case r.CreatedAt.IsZero():
		return invalid("the record has no date")
	case strings.TrimSpace(r.Text) == "":
		return invalid("the record has no text")
	}
	switch r.Kind {
	case store.KindJournalEntry:
		if !r.Genre.Valid() {
			return invalid(fmt.Sprintf("the genre %q is not one of an entry", r.Genre))
		}
	case store.KindFact:
		switch {
		case !r.Level.Valid():
			return invalid(fmt.Sprintf("the level %q is not one of a fact", r.Level))
		case !r.Nature.Valid():
			return invalid(fmt.Sprintf("the nature %q is not one of a fact", r.Nature))
		case !r.Origin.Valid():
			return invalid(fmt.Sprintf("the origin %q is not one of a fact", r.Origin))
		case r.State != "" && !r.State.Valid():
			return invalid(fmt.Sprintf("the state %q is not one of a fact", r.State))
		case r.ReplacedByRef != "" && r.State != StateReplaced:
			return invalid("a fact that is not replaced names the fact that replaced it")
		}
	case store.KindSessionSummary, store.KindThread:
		// Their text is all they need.
	}
	return nil
}

// Keeper is what the domain of a kind of records does for every kind alike, in the unit of work it
// is bound to: reading, restoring, deleting and rewriting its records, each with its document in
// the index (search.Documents, bound to the same unit of work). Every method is scoped to the
// person; an id of another kind, or not of the person, is no record of it.
type Keeper interface {
	// Get returns the records of ids the person holds, of the kind of the keeper, in any order;
	// it leaves out the others.
	Get(ctx context.Context, person int64, ids []int64) ([]Record, error)
	// Restore writes r, of the kind of the keeper, as a new record with its date, and its document,
	// and returns its new id; when the person holds a record of the same kind, project, date and
	// text already, it writes nothing and returns the id of that record.
	Restore(ctx context.Context, person int64, r Restored) (int64, error)
	// Delete deletes the record id and its document, its full-text entry and its vector, and
	// returns its text as it was; ErrNotFound when the person holds no such record.
	Delete(ctx context.Context, person, id int64) (Text, error)
	// Texts returns the text of the records of ids the person holds, in any order; it leaves out
	// the others.
	Texts(ctx context.Context, person int64, ids []int64) ([]Text, error)
	// Rewrite replaces the fields of text of the record t.ID by those t holds, and the text of its
	// document, which loses its vector; the record keeps its id and its date. ErrNotFound when the
	// person holds no such record.
	Rewrite(ctx context.Context, person int64, t Text) error
	// OfSessions returns the ids of the records of the kind of the keeper that sessions wrote;
	// none for a fact.
	OfSessions(ctx context.Context, person int64, sessions []SessionKey) ([]int64, error)
}

// KindKeeper is the Keeper of one kind, bound to a unit of work as the domain of the kind builds
// it, which the domain gives to Fx with AsKeeper.
type KindKeeper struct {
	// Kind is the kind of the records it keeps.
	Kind store.Kind
	// Keeper returns it bound to a unit of work.
	Keeper store.Repository[Keeper]
}

// KeepersGroup is the Fx group of the KindKeeper of every kind, which the Keepers of the server
// reads.
const KeepersGroup = `group:"records.keepers"`

// AsKeeper annotates the constructor of the KindKeeper of a kind so that Fx adds it to
// KeepersGroup.
func AsKeeper(constructor any) any {
	return fx.Annotate(constructor, fx.ResultTags(KeepersGroup))
}

// Keepers gives the Keeper of each kind, bound to a unit of work: Records dispatches `get` and the
// restore on them, the forgetting of internal/knowledge its deletions and its rewrites.
type Keepers interface {
	// Of returns the Keeper of kind bound to tx; store.ErrUnknownKind for a kind no domain keeps.
	Of(tx store.Tx, kind store.Kind) (Keeper, error)
}

// Found is what `get` found of the ids it was given.
type Found struct {
	// Records are the records the memory of the person holds, in the order of the ids.
	Records []Record
	// NotFound are the ids it does not hold, in the order of the ids: never given, forgotten, or
	// someone else's, alike.
	NotFound []int64
}

// Records reads and restores records whatever their kind, dispatching each id on the kind
// store.IDs keeps of it.
type Records interface {
	// Get reads the records of ids in full, in one unit of work that only reads: every record of
	// the person, live or not. An id twice is read once, at its first place. More than GetLimit
	// ids are refused with ErrTooMany.
	Get(ctx context.Context, person int64, ids []int64) (Found, error)
	// Restore writes rs into the memory of the person with their dates, in one unit of work, so
	// that they land together or none does, without merging the facts; it returns the id of each,
	// in the order of rs: a new one, or that of the same record held already. A record that
	// Restored.Validate refuses, a ref twice, a ReplacedByRef that names no fact of rs, or facts
	// whose ReplacedByRef lead back to themselves, is refused with ErrInvalidRestore, and nothing
	// is written; more than RestoreLimit records are refused with ErrTooMany.
	Restore(ctx context.Context, person int64, rs []Restored) ([]int64, error)
}

// Job names a piece of durable work that waits in the tables of a domain: its person and the row
// that holds it. Finding what waits is the one read of the work in the background across people,
// and it reads these alone, never what the rows hold.
type Job struct {
	// Person is the person the work is for.
	Person int64
	// ID is the row that holds the work in the table of its domain.
	ID int64
}

// Key returns the key of j, which ParseJob reads back: the key a work of internal/jobs gives each
// piece of its work.
func (j Job) Key() string {
	return strconv.FormatInt(j.Person, 10) + "/" + strconv.FormatInt(j.ID, 10)
}

// ParseJob returns the Job whose key is key; ErrInvalidJob when key is no key of a job.
func ParseJob(key string) (Job, error) {
	person, id, ok := strings.Cut(key, "/")
	if !ok {
		return Job{}, fmt.Errorf("%w: %q", ErrInvalidJob, key)
	}
	p, err := strconv.ParseInt(person, 10, 64)
	if err != nil || p <= 0 {
		return Job{}, fmt.Errorf("%w: %q", ErrInvalidJob, key)
	}
	i, err := strconv.ParseInt(id, 10, 64)
	if err != nil || i <= 0 {
		return Job{}, fmt.Errorf("%w: %q", ErrInvalidJob, key)
	}
	return Job{Person: p, ID: i}, nil
}
