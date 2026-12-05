package convert

import (
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// Values pairs each value of a type of a domain with the value of an enum of the schema that
// stands for it: the words of the database with the names of the API, which change apart.
type Values[D, S comparable] map[D]S

// Wire returns the value of the schema of d; the zero value, UNSPECIFIED, for a value the schema
// has none for.
func (v Values[D, S]) Wire(d D) S {
	return v[d]
}

// Domain returns the value of the domain s stands for; false for UNSPECIFIED, and for a value of
// a newer schema the server does not know.
func (v Values[D, S]) Domain(s S) (D, bool) {
	for d, wire := range v {
		if wire == s {
			return d, true
		}
	}
	var none D
	return none, false
}

// Kinds are the kinds of the records.
var Kinds = Values[store.Kind, rememberv1.Kind]{
	store.KindJournalEntry:   rememberv1.Kind_KIND_JOURNAL_ENTRY,
	store.KindSessionSummary: rememberv1.Kind_KIND_SESSION_SUMMARY,
	store.KindThread:         rememberv1.Kind_KIND_THREAD,
	store.KindFact:           rememberv1.Kind_KIND_FACT,
}

// Levels are the levels of the records.
var Levels = Values[records.Level, rememberv1.Level]{
	records.LevelUser:         rememberv1.Level_LEVEL_USER,
	records.LevelOrganization: rememberv1.Level_LEVEL_ORGANIZATION,
	records.LevelProject:      rememberv1.Level_LEVEL_PROJECT,
}

// States are the states of the facts.
var States = Values[records.State, rememberv1.FactState]{
	records.StateActive:    rememberv1.FactState_FACT_STATE_ACTIVE,
	records.StateReplaced:  rememberv1.FactState_FACT_STATE_REPLACED,
	records.StateContested: rememberv1.FactState_FACT_STATE_CONTESTED,
}

// Genres are the genres of the journal entries.
var Genres = Values[records.Genre, rememberv1.JournalGenre]{
	records.GenreChange:     rememberv1.JournalGenre_JOURNAL_GENRE_CHANGE,
	records.GenreCorrection: rememberv1.JournalGenre_JOURNAL_GENRE_CORRECTION,
	records.GenreFailure:    rememberv1.JournalGenre_JOURNAL_GENRE_FAILURE,
	records.GenreResearch:   rememberv1.JournalGenre_JOURNAL_GENRE_RESEARCH,
	records.GenreDecision:   rememberv1.JournalGenre_JOURNAL_GENRE_DECISION,
}

// Natures are the natures of the facts.
var Natures = Values[records.Nature, rememberv1.FactNature]{
	records.NatureRule:       rememberv1.FactNature_FACT_NATURE_RULE,
	records.NatureDecision:   rememberv1.FactNature_FACT_NATURE_DECISION,
	records.NaturePreference: rememberv1.FactNature_FACT_NATURE_PREFERENCE,
	records.NaturePitfall:    rememberv1.FactNature_FACT_NATURE_PITFALL,
	records.NatureHowItWorks: rememberv1.FactNature_FACT_NATURE_HOW_IT_WORKS,
	records.NaturePointer:    rememberv1.FactNature_FACT_NATURE_POINTER,
}

// Origins are the origins of the facts.
var Origins = Values[records.Origin, rememberv1.FactOrigin]{
	records.OriginSaidByUser: rememberv1.FactOrigin_FACT_ORIGIN_SAID_BY_USER,
	records.OriginObserved:   rememberv1.FactOrigin_FACT_ORIGIN_OBSERVED,
	records.OriginInferred:   rememberv1.FactOrigin_FACT_ORIGIN_INFERRED,
}
