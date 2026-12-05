// Package searchtest is the contract every implementation of the repositories of the index passes:
// Documents, bound to the units of work of a store, Index and Vectors.
package searchtest

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// Repositories are the repositories of the index of one engine, on one new database.
type Repositories struct {
	// Store runs the units of work Documents is bound to.
	Store store.Store
	// Documents writes the documents, in a unit of work of Store.
	Documents store.Repository[search.Documents]
	// Index reads the documents and their full text.
	Index search.Index
	// Vectors keeps the vectors of the documents; RunIndex leaves it unused.
	Vectors search.Vectors
	// Ledger is the ledger of the runner of the work in the background over the same database,
	// where RunVectors and RunIndex set people aside.
	Ledger jobs.Ledger
	// Owner and Other are two people the database knows, who have nothing yet.
	Owner, Other int64
}

var (
	goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	tools     = project.Project{Key: "github.com/golang/tools", Organization: "github.com/golang", Name: "tools"}
	notes     = project.Project{Key: "folder:notes", Name: "notes"}
	day       = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	first     = records.SessionKey{Agent: "claude-code", ID: "s1"}
	second    = records.SessionKey{Agent: "claude-code", ID: "s2"}
)

// model and other are the names of two models of vectors.
const model, other = "bge-m3", "e5"

// RunIndex runs the contract of Documents and Index against the repositories open returns, each
// new to its test.
func RunIndex(t *testing.T, open func(t *testing.T) Repositories) {
	t.Helper()

	t.Run("reads back the documents it wrote", func(t *testing.T) {
		r := open(t)
		d := fact(records.LevelProject, goProject, records.StateActive, "The scheduler preempts goroutines at safe points.")
		thread := search.Document{
			Kind: store.KindThread, Project: goProject.Key, Organization: goProject.Organization, Session: first,
			CreatedAt: day.Add(time.Nanosecond), Text: "Pairing a second machine. The join step fails.",
			FirstLine: "Pairing a second machine.", Live: true,
		}

		ids := put(t, r, r.Owner, d, thread)

		d.ID, thread.ID = ids[0], ids[1]
		assert.Equal(t, []search.Document{d, thread}, documents(t, r, r.Owner, ids...))
	})

	t.Run("writes a document again in place of the one it had", func(t *testing.T) {
		r := open(t)
		id := put(t, r, r.Owner, entry(goProject, "The build caches the modules."))[0]
		again := entry(goProject, "The linker strips the symbols.")
		again.ID, again.FirstLine = id, "The linker strips them."

		require.NoError(t, write(t, r, func(ctx context.Context, docs search.Documents) error {
			return docs.Put(ctx, r.Owner, again)
		}))

		assert.Equal(t, []search.Document{again}, documents(t, r, r.Owner, id))
		assert.Empty(t, match(t, r, r.Owner, search.Filter{All: true}, "caches"))
		assert.Equal(t, []int64{id}, match(t, r, r.Owner, search.Filter{All: true}, "linker"))
	})

	t.Run("keeps out the documents of a unit of work undone", func(t *testing.T) {
		r := open(t)
		var id int64

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			id, err = tx.IDs().Next(ctx, r.Owner, store.KindJournalEntry)
			require.NoError(t, err)
			d := entry(goProject, "The race detector slows the tests.")
			d.ID = id
			require.NoError(t, r.Documents(tx).Put(ctx, r.Owner, d))
			return context.Canceled
		})

		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, documents(t, r, r.Owner, id))
		assert.Empty(t, match(t, r, r.Owner, search.Filter{All: true}, "race"))
	})

	t.Run("sets whether a record is live and where a fact stands", func(t *testing.T) {
		r := open(t)
		id := put(t, r, r.Owner, fact(records.LevelProject, goProject, records.StateActive, "Vet runs before the tests."))[0]
		place := records.Place{Level: records.LevelProject, Key: goProject.Key}
		scope, merging := search.Within(goProject), search.Filter{Place: &place}
		steps := []struct {
			live          bool
			state         records.State
			scope, places bool
		}{
			{false, records.StateReplaced, false, false},
			{false, records.StateContested, false, true},
			{true, records.StateActive, true, true},
		}

		for _, step := range steps {
			require.NoError(t, setLive(t, r, r.Owner, id, step.live, step.state))

			got := documents(t, r, r.Owner, id)
			require.Len(t, got, 1)
			assert.Equal(t, step.live, got[0].Live, step.state)
			assert.Equal(t, step.state, got[0].State)
			assert.Equal(t, step.scope, slices.Contains(match(t, r, r.Owner, scope, "vet"), id), step.state)
			assert.Equal(t, step.places, slices.Contains(match(t, r, r.Owner, merging, "vet"), id), step.state)
		}
	})

	t.Run("closes a thread out of the scopes", func(t *testing.T) {
		r := open(t)
		thread := entry(goProject, "Pairing behind the VPN fails.")
		thread.Kind = store.KindThread
		id := put(t, r, r.Owner, thread)[0]

		require.NoError(t, setLive(t, r, r.Owner, id, false, ""))

		assert.Empty(t, match(t, r, r.Owner, search.Filter{All: true}, "pairing"))
	})

	t.Run("sets the life of no record without a document", func(t *testing.T) {
		r := open(t)
		theirs := put(t, r, r.Other, entry(goProject, "The proxy caches the modules."))[0]

		require.ErrorIs(t, setLive(t, r, r.Owner, theirs+1, false, ""), search.ErrDocumentNotFound)
		require.ErrorIs(t, setLive(t, r, r.Owner, theirs, false, ""), search.ErrDocumentNotFound)
		assert.True(t, documents(t, r, r.Other, theirs)[0].Live)
	})

	t.Run("deletes a document with its full text", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner, entry(goProject, "The cgo pointer rules."), entry(goProject, "The cgo call overhead."))

		require.NoError(t, remove(t, r, r.Owner, ids[0]))
		require.NoError(t, remove(t, r, r.Owner, ids[0]), "a record without a document changes nothing")

		assert.Empty(t, documents(t, r, r.Owner, ids[0]))
		assert.Equal(t, []int64{ids[1]}, match(t, r, r.Owner, search.Filter{All: true}, "cgo"))
		assert.Empty(t, match(t, r, r.Owner, search.Filter{All: true}, "pointer"))
	})

	t.Run("keeps the documents of a person to that person", func(t *testing.T) {
		r := open(t)
		theirs := entry(tools, "The kernel schedules the threads.")
		theirs.ID = put(t, r, r.Other, theirs)[0]
		mine := theirs
		mine.Text = "Mine now."

		putErr := write(t, r, func(ctx context.Context, docs search.Documents) error {
			return docs.Put(ctx, r.Owner, mine)
		})
		deleteErr := remove(t, r, r.Owner, theirs.ID)

		require.Error(t, putErr, "the id of the record of another person")
		require.NoError(t, deleteErr)
		assert.Empty(t, match(t, r, r.Owner, search.Filter{All: true}, "kernel"))
		assert.Empty(t, documents(t, r, r.Owner, theirs.ID))
		assert.Empty(t, projects(t, r, r.Owner))
		assert.Equal(t, []search.Document{theirs}, documents(t, r, r.Other, theirs.ID))
		assert.Equal(t, []int64{theirs.ID}, match(t, r, r.Other, search.Filter{All: true}, "kernel"))
	})

	t.Run("matches the words of a query and never reads its syntax", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner,
			entry(goProject, "SQLite keeps the index."),
			entry(goProject, "The cache is not shared."),
			entry(goProject, "Plain text near the end."))
		sqlite, not, near := ids[0], ids[1], ids[2]
		cases := map[string][]int64{
			`"sqlite`:            {sqlite},
			`sqlite*`:            {sqlite},
			`sqli*`:              nil,
			`NOT`:                {not},
			`-sqlite`:            {sqlite},
			`^sqlite`:            {sqlite},
			`sqlite AND`:         {sqlite},
			`NEAR(sqlite, 2)`:    {near, sqlite},
			`text:sqlite`:        {near, sqlite},
			`{text}: sqlite`:     {near, sqlite},
			`"" * ( ) : ^ - + .`: nil,
			``:                   nil,
			`   `:                nil,
			`sqlite's index`:     {sqlite},
			"\u0301 sqlite":      {sqlite},
			"\xff\xfe sqlite":    {sqlite},
			"sqlite\x00 NOT":     {sqlite, not},
		}

		for query, want := range cases {
			got, err := r.Index.Match(t.Context(), r.Owner, search.Filter{All: true}, query, 10)

			require.NoError(t, err, query)
			assert.ElementsMatch(t, want, got, query)
		}
	})

	t.Run("orders the matches best first", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner,
			entry(goProject, "A checkpoint runs."),
			entry(goProject, "The WAL grows until a checkpoint moves the WAL into the database."),
			entry(goProject, "Nothing to see here."))

		assert.Equal(t, []int64{ids[1], ids[0]}, match(t, r, r.Owner, search.Filter{All: true}, "wal checkpoint"))
	})

	t.Run("returns limit matches at most", func(t *testing.T) {
		r := open(t)
		var docs []search.Document
		for range 5 {
			docs = append(docs, entry(goProject, "Vacuum the database."))
		}
		put(t, r, r.Owner, docs...)

		got, err := r.Index.Match(t.Context(), r.Owner, search.Filter{All: true}, "vacuum", 3)
		require.NoError(t, err)
		assert.Len(t, got, 3)
		got, err = r.Index.Match(t.Context(), r.Owner, search.Filter{All: true}, "vacuum", 0)
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("reads the documents a filter matches", func(t *testing.T) {
		r := open(t)
		all := variety()
		ids := put(t, r, r.Owner, all...)
		for i := range all {
			all[i].ID = ids[i]
		}

		for name, f := range filters() {
			var want []int64
			for _, d := range all {
				if f.Matches(d) {
					want = append(want, d.ID)
				}
			}

			assert.ElementsMatch(t, want, match(t, r, r.Owner, f, "marker"), name)
		}
	})

	t.Run("reads a fact where records.PlaceIn places it", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner,
			fact(records.LevelOrganization, notes, records.StateActive, "A folder marker."),
			fact(records.LevelProject, project.Project{}, records.StateActive, "An outside marker."))
		inFolder, outside := ids[0], ids[1]

		assert.ElementsMatch(t, []int64{inFolder, outside}, match(t, r, r.Owner, search.Within(notes), "marker"))
		assert.Equal(t, []int64{outside}, match(t, r, r.Owner, search.Within(goProject), "marker"))
		assert.Equal(t, []int64{outside}, match(t, r, r.Owner, search.Within(project.Project{}), "marker"))
	})

	t.Run("lists the projects the person wrote in", func(t *testing.T) {
		r := open(t)
		put(t, r, r.Owner,
			entry(goProject, "The scheduler."),
			fact(records.LevelOrganization, goProject, records.StateActive, "Every repository uses gofumpt."),
			entry(notes, "A note."),
			entry(project.Project{}, "Outside any project."))
		put(t, r, r.Other, entry(tools, "The tools."))

		assert.Equal(t, []project.Project{notes, goProject}, projects(t, r, r.Owner))
	})

	t.Run("leaves out the ids without a document", func(t *testing.T) {
		r := open(t)
		mine := put(t, r, r.Owner, entry(goProject, "Mine."))[0]
		theirs := put(t, r, r.Other, entry(goProject, "Theirs."))[0]

		got := documents(t, r, r.Owner, theirs+1, theirs, mine)

		require.Len(t, got, 1)
		assert.Equal(t, mine, got[0].ID)
		assert.Empty(t, documents(t, r, r.Owner))
	})

	t.Run("asks for a purge with the unit of work that forgets", func(t *testing.T) {
		r := open(t)
		id := put(t, r, r.Other, entry(goProject, "The secret project codename."))[0]

		err := write(t, r, func(ctx context.Context, docs search.Documents) error {
			require.NoError(t, docs.Delete(ctx, r.Other, id))
			require.NoError(t, docs.Forgotten(ctx, r.Other))
			return context.Canceled
		})

		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, purging(t, r, 10), "a unit of work undone asks for nothing")
		require.NoError(t, forgotten(t, r, r.Owner))
		assert.Equal(t, []int64{r.Owner}, purging(t, r, 10))
	})

	t.Run("returns limit people at most, the longest waiting first", func(t *testing.T) {
		r := open(t)
		require.NoError(t, forgotten(t, r, r.Other))
		require.NoError(t, forgotten(t, r, r.Owner))
		require.NoError(t, forgotten(t, r, r.Other))

		assert.Equal(t, []int64{r.Other}, purging(t, r, 1))
		assert.Equal(t, []int64{r.Other, r.Owner}, purging(t, r, 10), "an ask again keeps its place")
		assert.Empty(t, purging(t, r, 0))
	})

	t.Run("purges the index of a person, and keeps the words of the documents left", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner, entry(goProject, "The cgo pointer rules."), entry(goProject, "The cgo call overhead."))
		theirs := put(t, r, r.Other, entry(goProject, "Their cgo notes."))[0]
		require.NoError(t, write(t, r, func(ctx context.Context, docs search.Documents) error {
			require.NoError(t, docs.Delete(ctx, r.Owner, ids[0]))
			return docs.Forgotten(ctx, r.Owner)
		}))

		require.NoError(t, r.Index.Purge(t.Context(), r.Owner))

		assert.Empty(t, purging(t, r, 10))
		assert.Equal(t, []int64{ids[1]}, match(t, r, r.Owner, search.Filter{All: true}, "cgo"))
		assert.Empty(t, match(t, r, r.Owner, search.Filter{All: true}, "pointer"))
		assert.Equal(t, []int64{theirs}, match(t, r, r.Other, search.Filter{All: true}, "cgo"))
		require.NoError(t, r.Index.Purge(t.Context(), r.Owner), "a person purged already")
		require.NoError(t, r.Index.Purge(t.Context(), r.Other), "a person who asked for nothing")
		assert.Empty(t, purging(t, r, 10))
	})

	t.Run("purges a person and leaves the others waiting", func(t *testing.T) {
		r := open(t)
		require.NoError(t, forgotten(t, r, r.Owner))
		require.NoError(t, forgotten(t, r, r.Other))

		require.NoError(t, r.Index.Purge(t.Context(), r.Owner))

		assert.Equal(t, []int64{r.Other}, purging(t, r, 10))
		require.NoError(t, r.Index.Purge(t.Context(), r.Other))
		assert.Empty(t, purging(t, r, 10))
	})

	t.Run("fails a purge cancelled before it begins, and keeps the ask", func(t *testing.T) {
		r := open(t)
		require.NoError(t, forgotten(t, r, r.Owner))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		require.ErrorIs(t, r.Index.Purge(ctx, r.Owner), context.Canceled)
		assert.Equal(t, []int64{r.Owner}, purging(t, r, 10))
	})

	t.Run("leaves out the people set aside from the purges, not those that wait for their next try", func(t *testing.T) {
		r := open(t)
		require.NoError(t, forgotten(t, r, r.Other))
		require.NoError(t, forgotten(t, r, r.Owner))
		now := day.Add(time.Hour)
		setAside := func(work string, person int64, count int, aside time.Time) {
			require.NoError(t, r.Ledger.Put(t.Context(), jobs.Attempts{
				Work: work, Key: strconv.FormatInt(person, 10), Count: count, Error: "PURGE_FAILED",
				NextAt: now.Add(time.Hour), SetAsideAt: aside,
			}))
		}

		setAside(search.PurgeWorkName, r.Other, 1, time.Time{})
		setAside("another."+search.PurgeWorkName, r.Owner, jobs.MaxAttempts, now)
		assert.Equal(t, []int64{r.Other, r.Owner}, purging(t, r, 10))
		setAside(search.PurgeWorkName, r.Other, jobs.MaxAttempts, now)
		assert.Equal(t, []int64{r.Owner}, purging(t, r, 10))
		assert.Equal(t, []int64{r.Owner}, purging(t, r, 1), "the people set aside take no place")
	})

	t.Run("refuses the context of a unit of work", func(t *testing.T) {
		r := open(t)

		require.NoError(t, r.Store.Read(t.Context(), func(ctx context.Context, _ store.Tx) error {
			_, matchErr := r.Index.Match(ctx, r.Owner, search.Filter{All: true}, "word", 1)
			_, documentsErr := r.Index.Documents(ctx, r.Owner, []int64{1})
			_, projectsErr := r.Index.Projects(ctx, r.Owner)
			_, purgingErr := r.Index.Purging(ctx, 1)
			purgeErr := r.Index.Purge(ctx, r.Owner)
			require.ErrorIs(t, matchErr, store.ErrNested)
			require.ErrorIs(t, documentsErr, store.ErrNested)
			require.ErrorIs(t, projectsErr, store.ErrNested)
			require.ErrorIs(t, purgingErr, store.ErrNested)
			require.ErrorIs(t, purgeErr, store.ErrNested)
			return nil
		}))
	})
}

// RunVectors runs the contract of Vectors against the repositories open returns, each new to its
// test.
func RunVectors(t *testing.T, open func(t *testing.T) Repositories) {
	t.Helper()

	t.Run("finds the documents without a vector of a model, the oldest first", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner, at(2, "Third."), at(0, "First."), at(1, "Second."))

		assert.Equal(t, []search.Unembedded{{ID: ids[1], Text: "First."}, {ID: ids[2], Text: "Second."}},
			unembedded(t, r, r.Owner, 2))
		assert.Equal(t, []int64{r.Owner}, waiting(t, r, model, 10))
		assert.Empty(t, unembedded(t, r, r.Other, 10))
	})

	t.Run("keeps the vectors it is given", func(t *testing.T) {
		r := open(t)
		docs := []search.Document{at(0, "First."), at(1, "Second."), at(2, "Third.")}
		ids := put(t, r, r.Owner, docs...)
		for i := range docs {
			docs[i].ID = ids[i]
		}

		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{
			{ID: ids[0], Text: "First.", Values: []float32{0.5, -0.25, 1e-30, 0}},
			{ID: ids[1], Text: "Second.", Values: []float32{-1, 3.4e38, -0, 0.125}},
		}))

		assert.Equal(t, []search.Embedded{
			{Document: docs[0], Values: []float32{0.5, -0.25, 1e-30, 0}},
			{Document: docs[1], Values: []float32{-1, 3.4e38, -0, 0.125}},
		}, load(t, r, r.Owner))
		assert.Equal(t, []search.Unembedded{{ID: ids[2], Text: "Third."}}, unembedded(t, r, r.Owner, 10))
		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{{ID: ids[2], Text: "Third.", Values: []float32{1}}}))
		assert.Empty(t, waiting(t, r, model, 10))
		assert.Empty(t, unembedded(t, r, r.Owner, 10))
	})

	t.Run("keeps the vectors of each model apart", func(t *testing.T) {
		r := open(t)
		id := put(t, r, r.Owner, at(0, "First."))[0]

		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, other, []search.Vector{{ID: id, Text: "First.", Values: []float32{1, 0}}}))

		assert.Empty(t, load(t, r, r.Owner))
		assert.Equal(t, []search.Unembedded{{ID: id, Text: "First."}}, unembedded(t, r, r.Owner, 10))
		assert.Equal(t, []int64{r.Owner}, waiting(t, r, model, 10))
		assert.Empty(t, waiting(t, r, other, 10))
	})

	t.Run("writes a vector again in place of the one it had", func(t *testing.T) {
		r := open(t)
		id := put(t, r, r.Owner, at(0, "First."))[0]

		for _, values := range [][]float32{{1, 0}, {0, 1}} {
			require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{{ID: id, Text: "First.", Values: values}}))
		}

		got := load(t, r, r.Owner)
		require.Len(t, got, 1)
		assert.Equal(t, []float32{0, 1}, got[0].Values)
	})

	t.Run("takes its vectors from a document whose text changes", func(t *testing.T) {
		r := open(t)
		d := at(0, "First.")
		d.ID = put(t, r, r.Owner, d)[0]
		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{{ID: d.ID, Text: "First.", Values: []float32{1}}}))

		d.FirstLine = "The first one."
		require.NoError(t, write(t, r, func(ctx context.Context, docs search.Documents) error { return docs.Put(ctx, r.Owner, d) }))
		assert.Len(t, load(t, r, r.Owner), 1, "the same text keeps its vector")

		d.Text = "Rewritten."
		require.NoError(t, write(t, r, func(ctx context.Context, docs search.Documents) error { return docs.Put(ctx, r.Owner, d) }))
		assert.Empty(t, load(t, r, r.Owner))
		assert.Equal(t, []search.Unembedded{{ID: d.ID, Text: "Rewritten."}}, unembedded(t, r, r.Owner, 10))
	})

	t.Run("keeps no vector of a text gone or of a document deleted", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner, at(0, "First."), at(1, "Second."))
		require.NoError(t, remove(t, r, r.Owner, ids[1]))

		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{
			{ID: ids[0], Text: "An older text.", Values: []float32{1}},
			{ID: ids[1], Text: "Second.", Values: []float32{1}},
		}))

		assert.Empty(t, load(t, r, r.Owner))
		assert.Equal(t, []search.Unembedded{{ID: ids[0], Text: "First."}}, unembedded(t, r, r.Owner, 10))
	})

	t.Run("deletes the vectors of a document deleted", func(t *testing.T) {
		r := open(t)
		id := put(t, r, r.Owner, at(0, "First."))[0]
		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{{ID: id, Text: "First.", Values: []float32{1}}}))

		require.NoError(t, remove(t, r, r.Owner, id))

		assert.Empty(t, load(t, r, r.Owner))
		assert.Empty(t, waiting(t, r, model, 10))
	})

	t.Run("gives the documents it loads as they stand", func(t *testing.T) {
		r := open(t)
		id := put(t, r, r.Owner, fact(records.LevelUser, goProject, records.StateActive, "Prefers small commits."))[0]
		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{{ID: id, Text: "Prefers small commits.", Values: []float32{1}}}))

		require.NoError(t, setLive(t, r, r.Owner, id, false, records.StateContested))

		got := load(t, r, r.Owner)
		require.Len(t, got, 1)
		assert.False(t, got[0].Document.Live)
		assert.Equal(t, records.StateContested, got[0].Document.State)
	})

	t.Run("keeps the vectors of a person to that person", func(t *testing.T) {
		r := open(t)
		doc := at(0, "Mine.")
		doc.ID = put(t, r, r.Owner, doc)[0]

		require.NoError(t, r.Vectors.Put(t.Context(), r.Other, model, []search.Vector{{ID: doc.ID, Text: "Mine.", Values: []float32{1}}}))
		assert.Empty(t, load(t, r, r.Owner), "another person keeps no vector of the document")
		assert.Len(t, unembedded(t, r, r.Owner, 10), 1)
		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{{ID: doc.ID, Text: "Mine.", Values: []float32{1}}}))

		assert.Equal(t, []search.Embedded{{Document: doc, Values: []float32{1}}}, load(t, r, r.Owner))
		assert.Empty(t, load(t, r, r.Other))
		assert.Empty(t, get(t, r, r.Other, model, doc.ID))
		assert.Empty(t, unembedded(t, r, r.Owner, 10))
	})

	t.Run("returns limit people at most, the longest waiting first", func(t *testing.T) {
		r := open(t)
		put(t, r, r.Other, at(0, "Theirs."))
		put(t, r, r.Owner, at(1, "Mine."))

		assert.Equal(t, []int64{r.Other}, waiting(t, r, model, 1))
		assert.Equal(t, []int64{r.Other, r.Owner}, waiting(t, r, model, 10))
		assert.Empty(t, waiting(t, r, model, 0))
		assert.Empty(t, unembedded(t, r, r.Owner, 0))
	})

	t.Run("leaves out the people set aside, not those that wait for their next try", func(t *testing.T) {
		r := open(t)
		put(t, r, r.Other, at(0, "Theirs."))
		put(t, r, r.Owner, at(1, "Mine."))
		now := day.Add(time.Hour)
		setAside := func(work string, person int64, count int, aside time.Time) {
			require.NoError(t, r.Ledger.Put(t.Context(), jobs.Attempts{
				Work: work, Key: strconv.FormatInt(person, 10), Count: count, Error: "EMBEDDER_FAILED",
				NextAt: now.Add(time.Hour), SetAsideAt: aside,
			}))
		}

		setAside(search.EmbedWorkName, r.Other, 1, time.Time{})
		setAside("another."+search.EmbedWorkName, r.Owner, jobs.MaxAttempts, now)
		assert.Equal(t, []int64{r.Other, r.Owner}, waiting(t, r, model, 10))
		setAside(search.EmbedWorkName, r.Other, jobs.MaxAttempts, now)
		assert.Equal(t, []int64{r.Owner}, waiting(t, r, model, 10))
		assert.Equal(t, []int64{r.Owner}, waiting(t, r, model, 1), "the people set aside take no place")
	})

	t.Run("reads the vectors of the documents asked for", func(t *testing.T) {
		r := open(t)
		ids := put(t, r, r.Owner, at(0, "First."), at(1, "Second."), at(2, "Third."))
		theirs := put(t, r, r.Other, at(0, "Theirs."))[0]
		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, model, []search.Vector{
			{ID: ids[0], Text: "First.", Values: []float32{0.5, -0.25}},
			{ID: ids[1], Text: "Second.", Values: []float32{-1, 3.4e38}},
		}))
		require.NoError(t, r.Vectors.Put(t.Context(), r.Owner, other, []search.Vector{{ID: ids[0], Text: "First.", Values: []float32{1, 0, 0}}}))
		require.NoError(t, r.Vectors.Put(t.Context(), r.Other, model, []search.Vector{{ID: theirs, Text: "Theirs.", Values: []float32{1}}}))

		assert.Equal(t, map[int64][]float32{ids[0]: {0.5, -0.25}, ids[1]: {-1, 3.4e38}},
			get(t, r, r.Owner, model, ids[0], ids[1], ids[2], theirs, ids[2]+1000))
		assert.Equal(t, map[int64][]float32{ids[0]: {1, 0, 0}}, get(t, r, r.Owner, other, ids...))
		assert.Empty(t, get(t, r, r.Other, model, ids...))
		assert.Empty(t, get(t, r, r.Owner, model))
	})

	t.Run("refuses the context of a unit of work", func(t *testing.T) {
		r := open(t)

		require.NoError(t, r.Store.Read(t.Context(), func(ctx context.Context, _ store.Tx) error {
			_, waitingErr := r.Vectors.Waiting(ctx, model, 1)
			_, unembeddedErr := r.Vectors.Unembedded(ctx, r.Owner, model, 1)
			putErr := r.Vectors.Put(ctx, r.Owner, model, []search.Vector{{ID: 1, Text: "First.", Values: []float32{1}}})
			_, loadErr := r.Vectors.Load(ctx, r.Owner, model)
			_, getErr := r.Vectors.Get(ctx, r.Owner, model, []int64{1})
			require.ErrorIs(t, waitingErr, store.ErrNested)
			require.ErrorIs(t, unembeddedErr, store.ErrNested)
			require.ErrorIs(t, putErr, store.ErrNested)
			require.ErrorIs(t, loadErr, store.ErrNested)
			require.ErrorIs(t, getErr, store.ErrNested)
			return nil
		}))
	})
}

// entry returns the document of a live journal entry of the session first, written in p.
func entry(p project.Project, text string) search.Document {
	return search.Document{
		Kind: store.KindJournalEntry, Project: p.Key, Organization: p.Organization, Session: first,
		CreatedAt: day, Text: text, FirstLine: text, Live: true,
	}
}

// at returns the document of an entry written outside any project, hours after day.
func at(hours int, text string) search.Document {
	d := entry(project.Project{}, text)
	d.CreatedAt = day.Add(time.Duration(hours) * time.Hour)
	return d
}

// fact returns the document of a fact of level, written in p, in state.
func fact(level records.Level, p project.Project, state records.State, statement string) search.Document {
	return search.Document{
		Kind: store.KindFact, Project: p.Key, Organization: p.Organization, Level: level, State: state,
		CreatedAt: day, Text: statement, FirstLine: statement, Live: state.Live(),
	}
}

// variety returns documents of every kind, project, level, state and session, each with the word
// marker, for the filters to tell apart.
func variety() []search.Document {
	var docs []search.Document
	for _, p := range []project.Project{goProject, tools, notes, {}} {
		e := entry(p, "An entry marker.")
		summary := entry(p, "A summary marker.")
		summary.Kind, summary.Session, summary.CreatedAt = store.KindSessionSummary, second, day.Add(time.Hour)
		open := entry(p, "An open thread marker.")
		open.Kind, open.CreatedAt = store.KindThread, day.Add(2*time.Hour)
		closed := open
		closed.Live = false
		docs = append(docs, e, summary, open, closed)
		for _, level := range records.Levels() {
			for _, state := range records.States() {
				f := fact(level, p, state, "A fact marker.")
				f.CreatedAt = day.Add(3 * time.Hour)
				docs = append(docs, f)
			}
		}
	}
	return docs
}

// filters returns the filters the variety tells apart, by name.
func filters() map[string]search.Filter {
	places := map[string]records.Place{
		"user":                 {Level: records.LevelUser},
		"user keyed":           {Level: records.LevelUser, Key: goProject.Key},
		"organization":         {Level: records.LevelOrganization, Key: goProject.Organization},
		"organization unnamed": {Level: records.LevelOrganization},
		"project":              {Level: records.LevelProject, Key: goProject.Key},
		"folder":               {Level: records.LevelProject, Key: notes.Key},
		"project unnamed":      {Level: records.LevelProject},
		"no level":             {Key: goProject.Key},
	}
	all := map[string]search.Filter{
		"all":     {All: true},
		"go":      search.Within(goProject),
		"tools":   search.Within(tools),
		"notes":   search.Within(notes),
		"outside": search.Within(project.Project{}),
	}
	for name, place := range places {
		all["place "+name] = search.Filter{Place: &place}
	}
	for name, f := range map[string]search.Filter{"go": search.Within(goProject), "all": {All: true}} {
		before := f
		before.Before = day.Add(90 * time.Minute)
		all[name+" before"] = before
		recent := f
		recent.Session, recent.Since = first, day.Add(-time.Hour)
		all[name+" without the session"] = recent
		window := f
		window.Session, window.Since = second, day.Add(time.Hour)
		all[name+" without the window"] = window
	}
	place := records.Place{Level: records.LevelProject, Key: goProject.Key}
	all["place before"] = search.Filter{Place: &place, Before: day.Add(time.Hour)}
	return all
}

// put writes docs as the documents of new records of person, in one unit of work, and returns
// their ids, in the order of docs.
func put(t *testing.T, r Repositories, person int64, docs ...search.Document) []int64 {
	t.Helper()
	ids := make([]int64, len(docs))
	require.NoError(t, r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		for i, d := range docs {
			id, err := tx.IDs().Next(ctx, person, d.Kind)
			require.NoError(t, err)
			d.ID, ids[i] = id, id
			require.NoError(t, r.Documents(tx).Put(ctx, person, d))
		}
		return nil
	}))
	return ids
}

// write runs fn with Documents in a unit of work.
func write(t *testing.T, r Repositories, fn func(ctx context.Context, docs search.Documents) error) error {
	t.Helper()
	return r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return fn(ctx, r.Documents(tx))
	})
}

func setLive(t *testing.T, r Repositories, person, id int64, live bool, state records.State) error {
	t.Helper()
	return write(t, r, func(ctx context.Context, docs search.Documents) error {
		return docs.SetLive(ctx, person, id, live, state)
	})
}

func remove(t *testing.T, r Repositories, person, id int64) error {
	t.Helper()
	return write(t, r, func(ctx context.Context, docs search.Documents) error {
		return docs.Delete(ctx, person, id)
	})
}

// forgotten asks for a purge of the index of person, in a unit of work of its own.
func forgotten(t *testing.T, r Repositories, person int64) error {
	t.Helper()
	return write(t, r, func(ctx context.Context, docs search.Documents) error {
		return docs.Forgotten(ctx, person)
	})
}

// purging returns the people who wait for a purge, limit at most.
func purging(t *testing.T, r Repositories, limit int) []int64 {
	t.Helper()
	people, err := r.Index.Purging(t.Context(), limit)
	require.NoError(t, err)
	return people
}

// documents returns the documents of ids, ordered by id.
func documents(t *testing.T, r Repositories, person int64, ids ...int64) []search.Document {
	t.Helper()
	docs, err := r.Index.Documents(t.Context(), person, ids)
	require.NoError(t, err)
	slices.SortFunc(docs, func(a, b search.Document) int { return int(a.ID - b.ID) })
	return docs
}

func match(t *testing.T, r Repositories, person int64, f search.Filter, text string) []int64 {
	t.Helper()
	ids, err := r.Index.Match(t.Context(), person, f, text, 1000)
	require.NoError(t, err)
	return ids
}

func projects(t *testing.T, r Repositories, person int64) []project.Project {
	t.Helper()
	got, err := r.Index.Projects(t.Context(), person)
	require.NoError(t, err)
	return got
}

func waiting(t *testing.T, r Repositories, model string, limit int) []int64 {
	t.Helper()
	people, err := r.Vectors.Waiting(t.Context(), model, limit)
	require.NoError(t, err)
	return people
}

// unembedded returns the documents of person without a vector of model.
func unembedded(t *testing.T, r Repositories, person int64, limit int) []search.Unembedded {
	t.Helper()
	docs, err := r.Vectors.Unembedded(t.Context(), person, model, limit)
	require.NoError(t, err)
	return docs
}

// get returns the vectors of m of the documents ids of person.
func get(t *testing.T, r Repositories, person int64, m string, ids ...int64) map[int64][]float32 {
	t.Helper()
	got, err := r.Vectors.Get(t.Context(), person, m, ids)
	require.NoError(t, err)
	return got
}

// load returns the documents of person with their vectors of model, ordered by id.
func load(t *testing.T, r Repositories, person int64) []search.Embedded {
	t.Helper()
	got, err := r.Vectors.Load(t.Context(), person, model)
	require.NoError(t, err)
	slices.SortFunc(got, func(a, b search.Embedded) int { return int(a.Document.ID - b.Document.ID) })
	return got
}
