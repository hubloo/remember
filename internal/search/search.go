// Package search owns the index of the memory (docs/memory.md): one document per record of every
// kind, which the full-text index and the vectors follow, and the hybrid search over them, full text
// and vectors fused by rank. It owns no record: each domain writes the document of its record in
// the unit of work that writes the record, through Documents bound to that unit of work, so that
// the index is never behind its rows.
//
// search/sqlite implements Documents, Index and Vectors, and gives Fx the
// store.Repository[Documents] every domain asks for. The Searcher serves `search`, the recall
// (internal/recall) and the merging of the facts (internal/knowledge); it implements the Dropper
// of internal/knowledge, so that a forgotten document leaves the vectors in memory before Forget
// answers.
//
// Its works in the background are `search.embed`, the embedder: the people with documents without
// a vector of the current model (Vectors.Waiting), each keyed by the person alone, each run
// embedding one batch of one person (Searcher.Embed), one batch at a time; Documents wakes it once
// a document it writes is kept. And `search.purge`, the purge of the full-text index after a
// forget: the people who asked for one (Index.Purging), each keyed by the person alone, each run
// writing the index again unless the run of another person did since the ask (Index.Purge);
// Documents.Forgotten wakes it once the ask is kept.
package search

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

var (
	// ErrInvalidScope is returned for words that name no scope.
	ErrInvalidScope = errors.New("INVALID_SCOPE")
	// ErrEmptyQuery is returned for a search with nothing to look for.
	ErrEmptyQuery = errors.New("EMPTY_QUERY")
	// ErrDocumentNotFound is returned for a record the index holds no document of.
	ErrDocumentNotFound = errors.New("DOCUMENT_NOT_FOUND")
)

// RRF is the k of the reciprocal rank fusion: a document scores the sum, over the lists it is in,
// of 1 / (RRF + its rank), from 1.
const RRF = 60

// Document is what the index keeps of a record, whatever its kind.
type Document struct {
	// ID is the id of its record.
	ID int64
	// Kind is the kind of its record.
	Kind store.Kind
	// Project is the key of the project the record was written in; empty for none.
	Project string
	// Organization is the organization of that project; for a fact of the organization level,
	// the organization it holds in.
	Organization string
	// Level is the level of a fact; empty for the other kinds.
	Level records.Level
	// State is where a fact stands, which tells a contested fact from a replaced one when the
	// merging looks for the facts of a place; empty for the other kinds.
	State records.State
	// Session is the session of an entry, a summary or a thread; zero for a fact.
	Session records.SessionKey
	// CreatedAt is when the record was written.
	CreatedAt time.Time
	// Text is what the search reads (docs/memory.md, the index): its words and its vector.
	Text string
	// FirstLine names the record in the recall and in `search`.
	FirstLine string
	// Live tells whether the record is live: not a replaced or a contested fact, nor a closed
	// thread. A scope holds live documents only.
	Live bool
}

// Documents writes the documents of the records, in the unit of work it is bound to, which writes
// their records. Every method is scoped to the person.
type Documents interface {
	// Put writes d as the document of the record d.ID, in place of the one it had: one whose text
	// changes loses its vector, which the embedder makes again. It wakes the embedder once the
	// unit of work is kept.
	Put(ctx context.Context, person int64, d Document) error
	// SetLive sets whether the record id is live, and the state of a fact: a fact replaced,
	// contested or active again, a thread closed. ErrDocumentNotFound for a record without a
	// document.
	SetLive(ctx context.Context, person, id int64, live bool, state records.State) error
	// Delete deletes the document of the record id, its full-text entry and its vector; a record
	// without a document changes nothing.
	Delete(ctx context.Context, person, id int64) error
	// Forgotten asks for a purge of the full-text index: the unit of work deletes the last copy of
	// what the person forgot. A deletion takes the words of a document out of the index, but the
	// structure of the index may keep the first letters of some until it is written again, which
	// the purge does. The ask lands with the unit of work, and wakes the purge, the work
	// search.purge, once it is kept.
	Forgotten(ctx context.Context, person int64) error
}

// Filter is the documents a search reads: those within a scope, or the facts of one place.
type Filter struct {
	// All reads every live document of the person, and ignores Project and Organization.
	All bool
	// Project is the key of the project whose records the scope holds: its entries, summaries,
	// threads and facts of the project level; empty for the records written outside any project.
	// The facts of the user level are within every scope.
	Project string
	// Organization is the organization whose facts the scope holds; empty for none.
	Organization string
	// Place, when set, reads the facts of that place alone, active or contested, and ignores All,
	// Project and Organization: the candidates of the merging of a fact.
	Place *records.Place
	// Before leaves out the documents created at or after it; zero leaves none out.
	Before time.Time
	// Session and Since leave out the documents of the session Session created at or after Since:
	// what the agent of that session still has in its context. A zero Session leaves none out.
	Session records.SessionKey
	// Since is the start of the window of Session.
	Since time.Time
}

// Within returns the Filter of a scope around p, the current project or the one NAMED names: the
// records of p, the facts of its organization and the facts of the user; for the zero p, the
// records written outside any project and the facts of the user.
func Within(p project.Project) Filter {
	return Filter{Project: p.Key, Organization: p.Organization}
}

// Matches tells whether f reads d. The full text and the vectors in memory read the same
// documents through it, the one in SQL, the other in Go.
func (f Filter) Matches(d Document) bool {
	if !f.Before.IsZero() && !d.CreatedAt.Before(f.Before) {
		return false
	}
	if !f.Session.IsZero() && d.Session == f.Session && !d.CreatedAt.Before(f.Since) {
		return false
	}
	if f.Place != nil {
		return d.Kind == store.KindFact && records.PlaceIn(d.Level, d.project()) == *f.Place &&
			(d.State == records.StateActive || d.State == records.StateContested)
	}
	if !d.Live {
		return false
	}
	if f.All {
		return true
	}
	if d.Kind != store.KindFact {
		return d.Project == f.Project
	}
	// A fact is where records.PlaceIn places it: one of the organization level written in a
	// folder holds in its project alone.
	switch place := records.PlaceIn(d.Level, d.project()); place.Level {
	case records.LevelUser:
		return true
	case records.LevelOrganization:
		return place.Key == f.Organization
	case records.LevelProject:
		return place.Key == f.Project
	default:
		return false
	}
}

// project returns what the document knows of the project its record was written in.
func (d Document) project() project.Project {
	return project.Project{Key: d.Project, Organization: d.Organization}
}

// Scope is where `search` looks.
type Scope string

const (
	// ScopeCurrent is the records of the current project, the facts of its organization and the
	// facts of the user.
	ScopeCurrent Scope = "current"
	// ScopeAll is every live record of the person.
	ScopeAll Scope = "all"
	// ScopeNamed is as ScopeCurrent, for the project Query.Named names.
	ScopeNamed Scope = "named"
)

// Scopes returns every scope.
func Scopes() []Scope {
	return []Scope{ScopeCurrent, ScopeAll, ScopeNamed}
}

// ParseScope returns the scope s names, ScopeCurrent for the empty string; ErrInvalidScope for
// none.
func ParseScope(s string) (Scope, error) {
	switch v := Scope(s); v {
	case "":
		return ScopeCurrent, nil
	case ScopeCurrent, ScopeAll, ScopeNamed:
		return v, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidScope, s)
	}
}

// Query is a hybrid search.
type Query struct {
	// Texts are the queries, each searched by its words and by its vector.
	Texts []string
	// Message is the message of the user a recall is for, searched by its vector alone, which
	// the embedder reads in its own language; empty for none.
	Message string
	// Scope is where to look.
	Scope Scope
	// Project is the project the session works in; the zero Project for none.
	Project project.Project
	// Named is the project ScopeNamed looks in: its key, or its name when one project of the
	// person alone has it.
	Named string
	// Before, Session and Since filter the scope further, as those of Filter: the recall reads the
	// records created before its message, without those of its own session of the last three
	// hours.
	Before time.Time
	// Session is the session whose recent records the search leaves out; zero for none.
	Session records.SessionKey
	// Since is the start of the window of Session.
	Since time.Time
	// Limit is how many documents to return at most.
	Limit int
}

// Hit is a document a search found, with its score.
type Hit struct {
	Document
	// Score is its score in the fusion by rank: the higher, the better.
	Score float64
}

// Results is what a search found.
type Results struct {
	// Hits are the documents found, the best first.
	Hits []Hit
	// Unknown tells that Query.Named names none of the projects of the person, or several: Hits
	// is then empty, and KnownProjects holds the projects of the person, none when the person has
	// none.
	Unknown bool
	// KnownProjects are the projects of the person when Unknown; empty otherwise.
	KnownProjects []project.Project
}

// Searcher searches the index of a person, outside any unit of work.
type Searcher interface {
	// Search returns the live documents of q.Scope, filtered as q says, that match q by their
	// words or by their meaning: the full-text list and the vector list of each text, the vector
	// list of the message, fused by rank (RRF), the best q.Limit first. A document without a
	// vector is found by its words alone. ErrEmptyQuery when q has neither text nor message.
	Search(ctx context.Context, person int64, q Query) (Results, error)
	// Similar returns the facts of place, active or contested, most similar to text by the same
	// hybrid search, the best limit first: the candidates of the merging of a new fact.
	Similar(ctx context.Context, person int64, place records.Place, text string, limit int) ([]Hit, error)
	// Embed makes the vectors of one batch of the documents of the person without a vector of the
	// current model: the run of the work `search.embed`.
	Embed(ctx context.Context, person int64) error
	// Drop takes the record id out of what the index keeps in memory: called once its document is
	// deleted, before Forget answers.
	Drop(ctx context.Context, person, id int64) error
}

// Index reads the documents and their full text outside units of work, and purges the full-text
// index in transactions of its own. Every method is scoped to the person but two: Purging, which
// finds the people who wait, as the work in the background does, and Purge, which writes the index
// of every person at once.
type Index interface {
	// Purging returns the people who wait for a purge of the full-text index they asked for
	// (Documents.Forgotten), the longest waiting first, limit at most, those set aside left out.
	Purging(ctx context.Context, limit int) ([]int64, error)
	// Purge writes the full-text index again from the documents, for every person at once, when
	// the person waits for a purge no other has run since they asked, and drops their ask; one who
	// waits for none changes nothing. The run of the work `search.purge`.
	Purge(ctx context.Context, person int64) error
	// Match returns the ids of the documents f reads whose text matches the words of text, the
	// best first, limit at most. The words are matched as words, never read as the syntax of the
	// engine.
	Match(ctx context.Context, person int64, f Filter, text string, limit int) ([]int64, error)
	// Documents returns the documents of ids, in any order; it leaves out the ids without one.
	Documents(ctx context.Context, person int64, ids []int64) ([]Document, error)
	// Projects returns the projects the records of the person were written in, by key.
	Projects(ctx context.Context, person int64) ([]project.Project, error)
}

// Vector is the vector of a document, made by one model.
type Vector struct {
	// ID is the id of the record of the document.
	ID int64
	// Text is the text the vector was made from.
	Text string
	// Values are its values, of the length of the model.
	Values []float32
}

// Unembedded is a document without a vector of the current model.
type Unembedded struct {
	// ID is the id of the record of the document.
	ID int64
	// Text is the text to embed.
	Text string
}

// Vectors keeps the vectors of the documents, outside units of work: the little-endian float32
// values of each, with the name of the model that made it.
type Vectors interface {
	// Waiting returns the people who have documents without a vector of model, those whose
	// documents waited the longest first, limit at most: the one read across people, which
	// returns their ids alone. It leaves out the people the runner of the work in the background
	// set aside (EmbedWorkName).
	Waiting(ctx context.Context, model string, limit int) ([]int64, error)
	// Unembedded returns the documents of the person without a vector of model, the oldest
	// first, limit at most.
	Unembedded(ctx context.Context, person int64, model string, limit int) ([]Unembedded, error)
	// Put keeps the vectors of model of the documents of the person; a vector of a document
	// deleted since, or whose text is no longer the text of the vector, is not kept.
	Put(ctx context.Context, person int64, model string, vectors []Vector) error
	// Load returns the documents of the person with their vectors of model, which the vector
	// search keeps in memory.
	Load(ctx context.Context, person int64, model string) ([]Embedded, error)
	// Get returns the vectors of model of the documents ids of the person, by id, which the
	// vector search reads to score its candidates exactly; it leaves out the ids of no vector.
	Get(ctx context.Context, person int64, model string, ids []int64) (map[int64][]float32, error)
}

// Embedded is a document with its vector, as the vector search keeps it in memory.
type Embedded struct {
	// Document is the document, with the text its vector was made from: the vector search keeps a
	// fingerprint of it, which tells a vector made from a text the document no longer holds.
	Document Document
	// Values are the values of its vector.
	Values []float32
}
