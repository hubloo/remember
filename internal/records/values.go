package records

import (
	"errors"
	"fmt"
	"slices"
)

var (
	// ErrInvalidLevel is returned for words that name no level.
	ErrInvalidLevel = errors.New("INVALID_LEVEL")
	// ErrInvalidGenre is returned for words that name no genre of an entry.
	ErrInvalidGenre = errors.New("INVALID_GENRE")
	// ErrInvalidNature is returned for words that name no nature of a fact.
	ErrInvalidNature = errors.New("INVALID_NATURE")
	// ErrInvalidOrigin is returned for words that name no origin of a fact.
	ErrInvalidOrigin = errors.New("INVALID_ORIGIN")
	// ErrInvalidState is returned for words that name no state of a fact.
	ErrInvalidState = errors.New("INVALID_STATE")
)

// The values below are the words of the prompts and of the database: lowercase, joined by hyphens
// (docs/memory.md), which a model answers and Parse reads back.

// Level is how widely a record holds.
type Level string

const (
	// LevelUser holds wherever the person works, in any project or none.
	LevelUser Level = "user"
	// LevelOrganization holds in every project of an organization.
	LevelOrganization Level = "organization"
	// LevelProject holds in one project.
	LevelProject Level = "project"
)

// Levels returns every level, the widest first.
func Levels() []Level {
	return []Level{LevelUser, LevelOrganization, LevelProject}
}

// Valid tells whether l is one of Levels.
func (l Level) Valid() bool { return slices.Contains(Levels(), l) }

// ParseLevel returns the level s names; ErrInvalidLevel for none.
func ParseLevel(s string) (Level, error) { return parse(s, Levels(), ErrInvalidLevel) }

// Genre is what a journal entry records.
type Genre string

const (
	// GenreChange is a change made to the project.
	GenreChange Genre = "change"
	// GenreCorrection is the person correcting the agent.
	GenreCorrection Genre = "correction"
	// GenreFailure is something tried that failed.
	GenreFailure Genre = "failure"
	// GenreResearch is something looked into, and what came out of it.
	GenreResearch Genre = "research"
	// GenreDecision is a choice made.
	GenreDecision Genre = "decision"
)

// Genres returns every genre.
func Genres() []Genre {
	return []Genre{GenreChange, GenreCorrection, GenreFailure, GenreResearch, GenreDecision}
}

// Valid tells whether g is one of Genres.
func (g Genre) Valid() bool { return slices.Contains(Genres(), g) }

// ParseGenre returns the genre s names; ErrInvalidGenre for none.
func ParseGenre(s string) (Genre, error) { return parse(s, Genres(), ErrInvalidGenre) }

// Nature is what a fact tells.
type Nature string

const (
	// NatureRule is what must always, or never, be done.
	NatureRule Nature = "rule"
	// NatureDecision is a choice made, and why.
	NatureDecision Nature = "decision"
	// NaturePreference is how the person wants the work done.
	NaturePreference Nature = "preference"
	// NaturePitfall is a trap met, and how to avoid it.
	NaturePitfall Nature = "pitfall"
	// NatureHowItWorks is how a part of the project works.
	NatureHowItWorks Nature = "how-it-works"
	// NaturePointer is where something is.
	NaturePointer Nature = "pointer"
)

// Natures returns every nature, in the order the recap gives the facts of a section.
func Natures() []Nature {
	return []Nature{NatureRule, NatureDecision, NaturePreference, NaturePitfall, NatureHowItWorks, NaturePointer}
}

// Valid tells whether n is one of Natures.
func (n Nature) Valid() bool { return slices.Contains(Natures(), n) }

// ParseNature returns the nature s names; ErrInvalidNature for none.
func ParseNature(s string) (Nature, error) { return parse(s, Natures(), ErrInvalidNature) }

// Origin is how the memory learned a fact, which tells how far to trust it.
type Origin string

const (
	// OriginSaidByUser is a fact the person said: replaced only by another the person said, or by
	// an explicit replaces.
	OriginSaidByUser Origin = "said-by-user"
	// OriginObserved is a fact a session saw happen.
	OriginObserved Origin = "observed"
	// OriginInferred is a fact the model concluded from what a session did.
	OriginInferred Origin = "inferred"
)

// Origins returns every origin.
func Origins() []Origin {
	return []Origin{OriginSaidByUser, OriginObserved, OriginInferred}
}

// Valid tells whether o is one of Origins.
func (o Origin) Valid() bool { return slices.Contains(Origins(), o) }

// ParseOrigin returns the origin s names; ErrInvalidOrigin for none.
func ParseOrigin(s string) (Origin, error) { return parse(s, Origins(), ErrInvalidOrigin) }

// State is where a fact stands.
type State string

const (
	// StateActive is a fact that holds: the recap and the recall may give it.
	StateActive State = "active"
	// StateReplaced is a fact a newer one replaced: readable by its id, out of the recap, the
	// recall and the search.
	StateReplaced State = "replaced"
	// StateContested is a fact a later one contradicted, until a later fact settles which holds.
	StateContested State = "contested"
)

// States returns every state.
func States() []State {
	return []State{StateActive, StateReplaced, StateContested}
}

// Valid tells whether s is one of States.
func (s State) Valid() bool { return slices.Contains(States(), s) }

// Live tells whether a fact in state s is live: the recap, the recall and the search give it.
func (s State) Live() bool { return s == StateActive }

// ParseState returns the state s names; ErrInvalidState for none.
func ParseState(s string) (State, error) { return parse(s, States(), ErrInvalidState) }

func parse[T ~string](s string, values []T, invalid error) (T, error) {
	if v := T(s); slices.Contains(values, v) {
		return v, nil
	}
	return "", fmt.Errorf("%w: %q", invalid, s)
}
