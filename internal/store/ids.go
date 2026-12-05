package store

import (
	"context"
	"errors"
	"slices"
)

// Kind is what an identifier names: the kind of the record it was given to, in words.
type Kind string

// The kinds of the records the agent sees, those of remember.v1.Kind. A domain whose records the
// agent sees adds its kind here, so that `get` knows every kind an identifier may name.
const (
	// KindJournalEntry is what one turn of a session did.
	KindJournalEntry Kind = "journal_entry"
	// KindSessionSummary is what a session did.
	KindSessionSummary Kind = "session_summary"
	// KindThread is something a session left undone.
	KindThread Kind = "thread"
	// KindFact is something worth knowing in later sessions.
	KindFact Kind = "fact"
)

// kinds lists the kinds of the records the agent sees.
var kinds = []Kind{KindJournalEntry, KindSessionSummary, KindThread, KindFact}

// Known tells whether k is one of the kinds of the records the agent sees.
func (k Kind) Known() bool {
	return slices.Contains(kinds, k)
}

// ErrUnknownKind is returned when an identifier is asked for a kind of record that is not one of
// the kinds the agent sees.
var ErrUnknownKind = errors.New("UNKNOWN_KIND")

// ErrIDNotFound is returned for an identifier the sequence never gave to the person.
var ErrIDNotFound = errors.New("ID_NOT_FOUND")

// IDs is the one sequence of identifiers of everything the agent sees: a plain number, so that
// `get 88123` needs no kind. A repository takes the identifier of a new record from it, in the unit
// of work that writes the record, and refuses a record that comes with one, so that a caller can
// never probe the identifiers of another person.
type IDs interface {
	// Next gives a new identifier to a record of kind of the person, greater than every identifier
	// given before; it fails for a person the store does not know. The identifier is never given
	// again, even once its record or its person is deleted; but one given in a unit of work that is
	// undone was never kept, and may be.
	Next(ctx context.Context, personID int64, kind Kind) (int64, error)
	// Kind returns the kind of the record id names, or ErrIDNotFound when the sequence never gave
	// id to the person.
	Kind(ctx context.Context, personID, id int64) (Kind, error)
}
