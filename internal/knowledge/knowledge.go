// Package knowledge owns the facts (docs/memory.md): what is worth knowing in later sessions, its
// place, its nature and its origin; where a fact comes from (the end of a session, `remember`, a
// restore), its merging with the facts of its place, and its state; and forgetting, of a record of
// any kind.
//
// A new fact waits as a Draft until it is merged: the end of a session (internal/session) adds
// its drafts through Drafts, bound to its unit of work. The facts are a kind of record: knowledge
// gives internal/records their records.Keeper (records.AsKeeper), whose Restore writes a fact as it
// comes, without merging, and writes the document of each fact through search.Documents, bound to
// the unit of work that writes it. knowledge/sqlite implements Facts, Drafts and Rewrites.
//
// Forgetting reaches every kind through records.Keepers: internal/journal deletes and rewrites the
// entries, internal/session the summaries and the threads, knowledge the facts. Once a record is
// deleted, Forget asks every Dropper to drop it from what it keeps in memory: search.Searcher
// implements it for the vectors, recall.Recalls for the recalls it keeps, at work or ready.
//
// Its work in the background: `knowledge.merge`, the drafts waiting (Drafts.Due), each run merging
// one (Merger.Merge); and `knowledge.rewrite`, the rewrites of forgotten records waiting
// (Rewrites.Due), each run rewriting the records of one (Rewriter.Rewrite).
package knowledge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

var (
	// ErrEmptyStatement is returned for a fact to remember without a statement.
	ErrEmptyStatement = errors.New("EMPTY_STATEMENT")
	// ErrFactNotFound is returned for an id that names no fact of the person: the replaces of
	// `remember`, among others.
	ErrFactNotFound = errors.New("FACT_NOT_FOUND")
	// ErrFactReplaced is returned for the replaces of `remember` that names a fact replaced
	// already: the fact that replaced it is the one to name.
	ErrFactReplaced = errors.New("FACT_REPLACED")
	// ErrDraftNotFound is returned for a draft the person does not hold: merged already.
	ErrDraftNotFound = errors.New("DRAFT_NOT_FOUND")
	// ErrRewriteNotFound is returned for a rewrite the person does not hold: done already.
	ErrRewriteNotFound = errors.New("REWRITE_NOT_FOUND")
	// ErrInvalidVerdict is returned for words that name no verdict of the merging.
	ErrInvalidVerdict = errors.New("INVALID_VERDICT")
)

// NotAFactError is the ErrFactNotFound of the replaces of `remember` that names a record the person
// holds of another kind than a fact: it says which, so that the agent learns what it named rather
// than that the memory holds nothing under the id.
type NotAFactError struct {
	// ID is the id the replaces named.
	ID int64
	// Kind is the kind of the record it names.
	Kind store.Kind
}

func (e *NotAFactError) Error() string {
	return fmt.Sprintf("the record %d is of kind %s: %v", e.ID, e.Kind, ErrFactNotFound)
}

// Unwrap returns ErrFactNotFound: the person holds no fact of the id.
func (e *NotAFactError) Unwrap() error { return ErrFactNotFound }

// Candidates is how many facts of its place the merging of a new fact compares it with, at most.
const Candidates = 5

const (
	// MergeWorkName names the work in the background that merges the drafts, and the attempts of
	// its items, which Drafts.Due reads: the end of a session wakes it once its drafts are kept.
	MergeWorkName = "knowledge.merge"
	// RewriteWorkName names the work in the background that rewrites the records a forgotten
	// record came from or produced, and the attempts of its items, which Rewrites.Due reads:
	// Forget wakes it.
	RewriteWorkName = "knowledge.rewrite"
)

// RewriteMisses is how many times the model may fail a rewrite before it forgets more: an answer
// that does not follow its schema, or leaves out a record or a field of one, and a failure of the
// model other than an outage. The rewrite then writes what the last answer rewrote whole, empties
// the fields of text of the other records and deletes their documents, and deletes the other
// drafts, so that the forgotten text never stays because the model misbehaves. Below
// jobs.MaxAttempts, so that the runner never sets aside a rewrite the model alone fails.
const RewriteMisses = 3

// Fact is something worth knowing in later sessions.
type Fact struct {
	// ID is its id in the sequence of the records; 0 for a fact not written yet.
	ID int64
	// Statement is the fact, in a sentence that holds on its own.
	Statement string
	// Place is where it holds: its level and its key.
	Place records.Place
	// Project is the project it was written in; the zero Project for none.
	Project project.Project
	// Nature is what it tells.
	Nature records.Nature
	// Origin is how the memory learned it.
	Origin records.Origin
	// Why is why it holds; empty when unknown.
	Why string
	// Sources are the ids of the journal entries it came from.
	Sources []int64
	// State is where it stands.
	State records.State
	// ReplacedBy is the id of the fact that replaced it; 0 for none, and when that fact was
	// forgotten.
	ReplacedBy int64
	// CreatedAt is when it was written.
	CreatedAt time.Time
}

// Draft is a new fact waiting to be merged.
type Draft struct {
	// ID is the row that holds it, not an id of the sequence of the records; 0 for a draft not
	// added yet.
	ID int64
	// Statement is the fact.
	Statement string
	// Place is where it holds, records.PlaceIn of its level and its project.
	Place records.Place
	// Project is the project it was written in.
	Project project.Project
	// Nature is what it tells.
	Nature records.Nature
	// Origin is how the memory learned it.
	Origin records.Origin
	// Why is why it holds.
	Why string
	// Sources are the ids of the journal entries it came from.
	Sources []int64
	// CreatedAt is when it was found: the date of the fact it becomes.
	CreatedAt time.Time
}

// Verdict is the answer of the merging prompt for a new fact.
type Verdict string

const (
	// VerdictNew writes the fact, active.
	VerdictNew Verdict = "new"
	// VerdictKnown gives the known fact the sources of the new one, writes nothing, and makes a
	// contested known fact active again.
	VerdictKnown Verdict = "known"
	// VerdictReplaces writes the fact, and makes the old one replaced by it. What the user said
	// stands against what was observed or inferred: a fact observed or inferred that would replace
	// one said by the user is dropped, as VerdictKnown without its sources.
	VerdictReplaces Verdict = "replaces"
	// VerdictContradicts writes the fact; for a fact said by the user, as VerdictReplaces. A fact
	// observed or inferred that contradicts one said by the user is dropped, as VerdictKnown
	// without its sources; one that contradicts another observed or inferred makes both contested.
	VerdictContradicts Verdict = "contradicts"
)

// ParseVerdict returns the verdict s names; ErrInvalidVerdict for none.
func ParseVerdict(s string) (Verdict, error) {
	switch v := Verdict(s); v {
	case VerdictNew, VerdictKnown, VerdictReplaces, VerdictContradicts:
		return v, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidVerdict, s)
	}
}

// Rewrite is the rewrite of the records a forgotten record came from or produced, waiting: it
// keeps the text of the forgotten record until its last rewrite is done, and no read reaches it.
type Rewrite struct {
	// ID is the row that holds it; 0 for a rewrite not added yet.
	ID int64
	// Forgotten is the text of the forgotten record.
	Forgotten records.Text
	// Records are the ids of the records to rewrite without it.
	Records []int64
	// Drafts are the rows of the drafts to rewrite without it: those of a forgotten entry that have
	// other sources. A draft a rewrite holds is not merged until the rewrite is done.
	Drafts []int64
	// Misses counts the runs of the rewrite the model failed, up to RewriteMisses.
	Misses int
}

// Facts keeps the facts, in the unit of work it is bound to. Every method is scoped to the person;
// the caller writes the document of a fact it writes or changes, in the same unit of work.
type Facts interface {
	// Add writes f and returns its id, which it takes from the sequence of the records
	// (store.KindFact); records.ErrIDGiven for a fact that comes with one.
	Add(ctx context.Context, person int64, f Fact) (int64, error)
	// Get returns the facts of ids, in any order; it leaves out the ids of no fact of the person.
	Get(ctx context.Context, person int64, ids []int64) ([]Fact, error)
	// Active returns the active facts of place: by nature, in the order of records.Natures, and
	// within a nature the most recent first. The recap reads them.
	Active(ctx context.Context, person int64, place records.Place) ([]Fact, error)
	// SetState sets the state of the fact id, and the fact that replaced it, 0 for none;
	// ErrFactNotFound for no fact of the person.
	SetState(ctx context.Context, person, id int64, state records.State, replacedBy int64) error
	// AddSources adds sources to the sources of the fact id: a known fact. ErrFactNotFound for no
	// fact of the person.
	AddSources(ctx context.Context, person, id int64, sources []int64) error
	// SourcedBy returns the ids of the facts entry is a source of.
	SourcedBy(ctx context.Context, person, entry int64) ([]int64, error)
	// DropSource takes entry, forgotten, out of the sources of every fact.
	DropSource(ctx context.Context, person, entry int64) error
	// ClearReplacedBy sets to 0 the replaced by of the facts a forgotten fact replaced, which stay
	// replaced.
	ClearReplacedBy(ctx context.Context, person, forgotten int64) error
	// Find returns the id of the fact of the project key, the date and the statement, which a
	// restore does not write again; false for none.
	Find(ctx context.Context, person int64, projectKey string, createdAt time.Time, statement string) (int64, bool, error)
	// Update replaces the statement and the why of the fact f.ID by those of f: a rewrite.
	// ErrFactNotFound for no fact of the person.
	Update(ctx context.Context, person int64, f Fact) error
	// Delete deletes the fact id; ErrFactNotFound for no fact of the person.
	Delete(ctx context.Context, person, id int64) error
}

// Drafts keeps the drafts waiting to be merged, in the unit of work it is bound to. Every method
// but Due is scoped to the person.
type Drafts interface {
	// Add keeps d and returns the row that holds it.
	Add(ctx context.Context, person int64, d Draft) (int64, error)
	// Get returns the draft id; ErrDraftNotFound when the person holds none.
	Get(ctx context.Context, person, id int64) (Draft, error)
	// SourcedBy returns the rows of the drafts entry is a source of.
	SourcedBy(ctx context.Context, person, entry int64) ([]int64, error)
	// DropSource takes entry, forgotten, out of the sources of every draft.
	DropSource(ctx context.Context, person, entry int64) error
	// Update replaces the statement and the why of the draft d.ID by those of d: a rewrite.
	// ErrDraftNotFound when the person holds none.
	Update(ctx context.Context, person int64, d Draft) error
	// Delete deletes the draft id: once merged, or once its only source is forgotten.
	// ErrDraftNotFound when the person holds none.
	Delete(ctx context.Context, person, id int64) error
	// Due returns the drafts waiting of every person, the oldest first, limit at most, those set
	// aside by the work in the background and those a rewrite holds left out: their person and
	// their row alone.
	Due(ctx context.Context, limit int) ([]records.Job, error)
}

// Rewrites keeps the rewrites of forgotten records waiting, in the unit of work it is bound to.
// Every method but Due is scoped to the person.
type Rewrites interface {
	// Add keeps r and returns the row that holds it.
	Add(ctx context.Context, person int64, r Rewrite) (int64, error)
	// Get returns the rewrite id; ErrRewriteNotFound when the person holds none.
	Get(ctx context.Context, person, id int64) (Rewrite, error)
	// Holds tells whether a rewrite of the person holds the draft row: one not done yet names it
	// among its drafts.
	Holds(ctx context.Context, person, draft int64) (bool, error)
	// Miss counts a run of the rewrite id the model failed, and returns its misses.
	// ErrRewriteNotFound when the person holds none.
	Miss(ctx context.Context, person, id int64) (int, error)
	// Delete deletes the rewrite id, and the text it kept, once its last record is rewritten.
	Delete(ctx context.Context, person, id int64) error
	// Due returns the rewrites waiting of every person, the oldest first, limit at most, those set
	// aside left out: their person and their row alone.
	Due(ctx context.Context, limit int) ([]records.Job, error)
}

// Statement is a fact an agent asks to remember.
type Statement struct {
	// Project is the project the session works in; the zero Project for none.
	Project project.Project
	// Statement is the fact, in a sentence that holds on its own.
	Statement string
	// Why is why it holds; empty when it goes without saying.
	Why string
	// Replaces is the id of the fact it replaces, when the agent knows it; 0 for none.
	Replaces int64
}

// Outcome is what became of a statement to remember.
type Outcome string

const (
	// OutcomeNew is a new fact.
	OutcomeNew Outcome = "new"
	// OutcomeKnown is a fact the memory knew already: nothing changed but its sources.
	OutcomeKnown Outcome = "known"
	// OutcomeReplaced is a new fact that replaced another.
	OutcomeReplaced Outcome = "replaced"
)

// Remembered is what Remember did.
type Remembered struct {
	// Outcome is what became of the statement.
	Outcome Outcome
	// ID is the id of the fact: the new one, or the one the memory knew already.
	ID int64
	// Replaced is the id of the fact it replaced, for OutcomeReplaced; 0 otherwise.
	Replaced int64
}

// Forgotten is what Forget did.
type Forgotten struct {
	// ID is the id of the record deleted.
	ID int64
	// Rewritten are the ids of the records the rewrite takes it out of, which keep their ids.
	Rewritten []int64
}

// Knowledge serves the tools that write the memory.
type Knowledge interface {
	// Remember places s with the strong model (the placing prompt), merges it with the facts of
	// its place and writes it, of origin said by the user: the merges of a person run one at a
	// time, those of Remember with those of the background. With s.Replaces, the fact it names
	// becomes replaced by the new one without asking the model; ErrFactNotFound, and nothing
	// written, when it names no fact of the person, a *NotAFactError when it names a record of
	// theirs of another kind, ErrFactReplaced when it names a fact replaced already.
	// ErrEmptyStatement for no statement.
	Remember(ctx context.Context, person int64, s Statement) (Remembered, error)
	// Forget deletes the record id, whatever its kind, with its document, its full-text entry and
	// its vector, in one unit of work that also keeps the rewrite of the records it came from or
	// produced (docs/memory.md, forgetting); then it drops it from every Dropper. A forgotten
	// entry leaves the sources of the facts and of the drafts: a draft it was the only source of
	// is deleted, the others wait for the rewrite, which holds them. The facts a forgotten fact
	// replaced stay replaced, their replaced by 0. Forget waits for the merge of the person under
	// way, so that no draft is merged as it is forgotten. records.ErrNotFound for an id the memory
	// of the person does not hold.
	Forget(ctx context.Context, person, id int64) (Forgotten, error)
}

// Merger merges the drafts: the run of the work `knowledge.merge`.
type Merger interface {
	// Merge finds the facts of the place of the draft id most similar to it, active or contested
	// (search.Searcher.Similar, Candidates at most), asks the strong model for the verdict when
	// there is one (the merging prompt), and writes it in one unit of work, the draft deleted. A
	// draft a rewrite holds waits for it: Merge does nothing, and the rewrite wakes the work once
	// done. ErrDraftNotFound for a draft merged already.
	Merge(ctx context.Context, person, id int64) error
}

// Rewriter rewrites the records a forgotten record came from or produced: the run of the work
// `knowledge.rewrite`.
type Rewriter interface {
	// Rewrite asks the strong model for the records of the rewrite id without what the forgotten
	// record said (the rewrite prompt), and writes each, with its document, through its
	// records.Keeper, and each draft, in one unit of work that deletes the rewrite; a record
	// forgotten since, or a draft deleted, is left out. A failure of the model counts a miss, and
	// the last of RewriteMisses forgets more. ErrRewriteNotFound for a rewrite done already.
	Rewrite(ctx context.Context, person, id int64) error
}

// Dropper drops a forgotten record from what a domain keeps in memory, before Forget answers:
// search.Searcher implements it, and recall.Recalls.
type Dropper interface {
	// Drop takes the record id of the person out of what it keeps in memory.
	Drop(ctx context.Context, person, id int64) error
}

// DroppersGroup is the Fx group of the Droppers, which Forget reads.
const DroppersGroup = `group:"knowledge.droppers"`

// AsDropper annotates the constructor of a Dropper so that Fx adds it to DroppersGroup.
func AsDropper(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Dropper)), fx.ResultTags(DroppersGroup))
}
