package sqlite_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/searchtest"
	"github.com/hubloo/remember/internal/store"
)

func TestIndexContract(t *testing.T) {
	searchtest.RunIndex(t, open)
}

func (f fixture) match(t *testing.T, text string) []int64 {
	t.Helper()
	ids, err := f.Index.Match(t.Context(), f.Owner, search.Filter{All: true}, text, 10)
	require.NoError(t, err)
	return ids
}

func TestTheFullTextMatchesTheFormsOfAWordWithOrWithoutItsAccents(t *testing.T) {
	f := newFixture(t)
	downloads := f.put(t, "The server downloads the model once.")
	resume := f.put(t, "The résumé of the session.")

	assert.Equal(t, []int64{downloads}, f.match(t, "downloading"))
	assert.Equal(t, []int64{resume}, f.match(t, "resume"))
	assert.Equal(t, []int64{resume}, f.match(t, "résumé"), "an accent written as a mark of its own")
}

func TestTheFullTextReadsAFewWordsOfAQuery(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, "The last word.")

	assert.Empty(t, f.match(t, strings.Repeat("filler ", 64)+"last"))
	assert.Equal(t, []int64{id}, f.match(t, strings.Repeat("filler ", 63)+"last"))
}

func TestForgettingADocumentTakesItsWordsOutOfTheIndex(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, "The secret project codename.")
	again := f.put(t, "Another one.")
	terms := []string{"codenam", "secret", "anoth", "rewritten"}
	require.Equal(t, map[string]int{"codenam": 1, "secret": 1, "anoth": 1, "rewritten": 0}, f.terms(t, terms...))

	require.NoError(t, f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		rewritten := search.Document{ID: again, Kind: store.KindJournalEntry, Text: "Rewritten.", Live: true}
		if err := f.Documents(tx).Put(ctx, f.Owner, rewritten); err != nil {
			return err
		}
		return f.Documents(tx).Delete(ctx, f.Owner, id)
	}))

	assert.Equal(t, map[string]int{"codenam": 0, "secret": 0, "anoth": 0, "rewritten": 1}, f.terms(t, terms...))
}

func TestTheFullTextOverwritesWhatItDeletes(t *testing.T) {
	f := newFixture(t)

	var secureDelete int
	require.NoError(t, f.db.QueryRowContext(t.Context(),
		"SELECT v FROM documents_fts_config WHERE k = 'secure-delete'").Scan(&secureDelete))

	assert.Equal(t, 1, secureDelete)
}

func TestADocumentWrittenWakesTheEmbedderOnceKept(t *testing.T) {
	f := newFixture(t)
	write := func(fail bool) error {
		return f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			id, err := tx.IDs().Next(ctx, f.Owner, store.KindJournalEntry)
			require.NoError(t, err)
			require.NoError(t, f.Documents(tx).Put(ctx, f.Owner, search.Document{
				ID: id, Kind: store.KindJournalEntry, Text: "The WAL.", Live: true,
			}))
			assert.Zero(t, f.wakes.of(search.EmbedWorkName), "nothing wakes before the unit of work is kept")
			if fail {
				return errFailure
			}
			return nil
		})
	}

	require.ErrorIs(t, write(true), errFailure)
	assert.Zero(t, f.wakes.of(search.EmbedWorkName), "a unit of work undone wakes nothing")
	require.NoError(t, write(false))
	assert.Equal(t, 1, f.wakes.of(search.EmbedWorkName))
}

func TestRemovingAPersonRemovesTheirDocumentsAndTheirWords(t *testing.T) {
	f := newFixture(t)
	f.put(t, "The scheduler.")
	require.Equal(t, map[string]int{"schedul": 1}, f.terms(t, "schedul"))

	_, err := f.db.ExecContext(t.Context(), "DELETE FROM people WHERE id = ?", f.Owner)
	require.NoError(t, err)

	var rows int
	require.NoError(t, f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM documents").Scan(&rows))
	assert.Zero(t, rows)
	assert.Equal(t, map[string]int{"schedul": 0}, f.terms(t, "schedul"))
}

func TestADocumentNeedsTheIDOfItsRecord(t *testing.T) {
	f := newFixture(t)

	err := f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return f.Documents(tx).Put(ctx, f.Owner, search.Document{Kind: store.KindFact, Text: "No id."})
	})

	require.ErrorContains(t, err, "names no record")
}

func TestTheIndexFailsOnAClosedDatabase(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.db.Close())

	_, matchErr := f.Index.Match(t.Context(), f.Owner, search.Filter{All: true}, "word", 1)
	_, documentsErr := f.Index.Documents(t.Context(), f.Owner, []int64{1})
	_, projectsErr := f.Index.Projects(t.Context(), f.Owner)

	require.ErrorContains(t, matchErr, "match the words of a query")
	require.ErrorContains(t, documentsErr, "read documents")
	require.ErrorContains(t, projectsErr, "list the projects")
}

func TestTheIndexFailsOnRowsItCannotRead(t *testing.T) {
	f := newFixture(t)
	f.loosen(t)

	_, documentsErr := f.Index.Documents(t.Context(), f.Owner, []int64{2})
	_, projectsErr := f.Index.Projects(t.Context(), f.Owner)

	require.ErrorContains(t, documentsErr, "read documents")
	require.ErrorContains(t, projectsErr, "list the projects")
}

func TestTheDocumentsFailOnATableTheyCannotWrite(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, "The scheduler.")
	_, err := f.db.ExecContext(t.Context(), "DROP TABLE vectors; DROP TABLE documents_fts; DROP TABLE documents")
	require.NoError(t, err)

	err = f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		docs := f.Documents(tx)
		putErr := docs.Put(ctx, f.Owner, search.Document{ID: id, Text: "Again."})
		liveErr := docs.SetLive(ctx, f.Owner, id, false, "")
		deleteErr := docs.Delete(ctx, f.Owner, id)
		require.ErrorContains(t, putErr, "write a document")
		require.ErrorContains(t, liveErr, "set whether a document is live")
		require.ErrorContains(t, deleteErr, "delete a document")
		return nil
	})
	require.NoError(t, err)
}
