package journal_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/journal/mocks"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// withKeeper runs fn with the keeper of the entries in a unit of work that writes, and returns its
// error.
func (h *harness) withKeeper(t *testing.T, fn func(ctx context.Context, k records.Keeper) error) error {
	t.Helper()
	return h.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return fn(ctx, h.keeper()(tx))
	})
}

// writeEntry writes e for person with the writer, and returns it with its id.
func (h *harness) writeEntry(t *testing.T, person int64, e journal.Entry) journal.Entry {
	t.Helper()
	require.NoError(t, h.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		e.ID, err = h.entries(tx).Add(ctx, person, e)
		return err
	}))
	return e
}

// entriesOf returns the entries ids of person.
func (h *harness) entriesOf(t *testing.T, person int64, ids ...int64) []journal.Entry {
	t.Helper()
	var found []journal.Entry
	require.NoError(t, h.store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		found, err = h.entries(tx).Get(ctx, person, ids)
		return err
	}))
	return found
}

// fixed is an entry of the project golang, every field set.
func fixed() journal.Entry {
	return journal.Entry{
		Session:   session,
		Turn:      3,
		Machine:   7,
		Project:   golang,
		Genre:     records.GenreChange,
		Line:      "Made ServeMux match the longest pattern.",
		Why:       "A handler answered the requests of another pattern.",
		Files:     []string{"src/net/http/server.go", "src/net/http/server_test.go"},
		CreatedAt: time.Date(2026, 12, 3, 9, 32, 0, 0, time.UTC),
	}
}

func TestKeeperKeepsTheJournalEntries(t *testing.T) {
	h := newHarness(t)

	assert.Equal(t, store.KindJournalEntry, journal.NewKeeper(h.entries, h.documentsRepository()).Kind)
}

func TestKeeperGetsTheEntriesAsTheAgentReadsThem(t *testing.T) {
	h := newHarness(t)
	inProject := h.writeEntry(t, h.owner, fixed())
	outside := fixed()
	outside.Project, outside.Files, outside.Why = project.Project{}, nil, ""
	outside = h.writeEntry(t, h.owner, outside)
	theirs := h.writeEntry(t, h.other, fixed())

	var got []records.Record
	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		var err error
		got, err = k.Get(ctx, h.owner, []int64{inProject.ID, outside.ID, theirs.ID})
		return err
	}))

	assert.ElementsMatch(t, []records.Record{
		{
			ID: inProject.ID, Kind: store.KindJournalEntry, Level: records.LevelProject, Project: golang,
			CreatedAt: inProject.CreatedAt,
			Text: "Made ServeMux match the longest pattern.\n" +
				"Why: A handler answered the requests of another pattern.\n" +
				"Genre: change\n" +
				"Files: src/net/http/server.go, src/net/http/server_test.go",
		},
		{
			ID: outside.ID, Kind: store.KindJournalEntry, Level: records.LevelUser, CreatedAt: outside.CreatedAt,
			Text: "Made ServeMux match the longest pattern.\nGenre: change",
		},
	}, got)
}

// restoredAt is the date of the records the tests restore.
var restoredAt = time.Date(2025, 4, 1, 8, 0, 0, 0, time.UTC)

func TestKeeperRestoresAnEntryWithItsDocumentOnce(t *testing.T) {
	h := newHarness(t)
	r := records.Restored{
		Kind:      store.KindJournalEntry,
		Project:   golang,
		CreatedAt: restoredAt,
		Text:      "Moved the benchmarks of net/http to their own file.",
		Session:   session,
		Genre:     records.GenreChange,
		Why:       "The tests ran them by default.",
	}
	var first, again int64

	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		var err error
		first, err = k.Restore(ctx, h.owner, r)
		return err
	}))
	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		var err error
		again, err = k.Restore(ctx, h.owner, r)
		return err
	}))

	assert.Equal(t, first, again, "the entry held already is not written again")
	assert.Equal(t, []journal.Entry{{
		ID: first, Session: session, Project: golang, Genre: records.GenreChange, Line: r.Text, Why: r.Why,
		CreatedAt: r.CreatedAt,
	}}, h.entriesOf(t, h.owner, first))
	d, ok := h.documents.get(first)
	require.True(t, ok)
	assert.Equal(t, r.Text, d.FirstLine)
	assert.Equal(t, 1, h.documents.count())
}

func TestKeeperRefusesARecordToRestoreThatIsNoValidEntry(t *testing.T) {
	h := newHarness(t)
	fact := records.Restored{Kind: store.KindFact, CreatedAt: restoredAt, Text: "A fact."}
	noGenre := records.Restored{Kind: store.KindJournalEntry, CreatedAt: restoredAt, Text: "An entry."}

	for _, r := range []records.Restored{fact, noGenre} {
		err := h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
			_, err := k.Restore(ctx, h.owner, r)
			return err
		})
		require.ErrorIs(t, err, records.ErrInvalidRestore)
	}
	assert.Zero(t, h.documents.count())
}

func TestKeeperDeletesAnEntryWithItsDocumentAndReturnsItsText(t *testing.T) {
	h := newHarness(t)
	h.model.answer = `{"genre": "change", "line": "Made ServeMux match the longest pattern.", "why": "It was wrong."}`
	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, h.add(t, h.owner, 7, turnTrace(session, 1))))
	e := h.written(t, h.owner, session)[0]
	var deleted records.Text

	require.ErrorIs(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		_, err := k.Delete(ctx, h.other, e.ID)
		return err
	}), records.ErrNotFound, "another person deletes nothing")
	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		var err error
		deleted, err = k.Delete(ctx, h.owner, e.ID)
		return err
	}))

	assert.Equal(t, records.Text{
		ID: e.ID, Kind: store.KindJournalEntry, Session: session,
		Fields: map[string]string{records.FieldLine: e.Line, records.FieldWhy: e.Why},
	}, deleted)
	assert.Empty(t, h.written(t, h.owner, session))
	assert.Zero(t, h.documents.count())
	require.ErrorIs(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		_, err := k.Delete(ctx, h.owner, e.ID)
		return err
	}), records.ErrNotFound)
}

func TestKeeperGivesTheTextsOfTheEntries(t *testing.T) {
	h := newHarness(t)
	e := h.writeEntry(t, h.owner, fixed())
	theirs := h.writeEntry(t, h.other, fixed())
	var texts []records.Text

	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		var err error
		texts, err = k.Texts(ctx, h.owner, []int64{e.ID, theirs.ID})
		return err
	}))

	assert.Equal(t, []records.Text{{
		ID: e.ID, Kind: store.KindJournalEntry, Session: session,
		Fields: map[string]string{records.FieldLine: e.Line, records.FieldWhy: e.Why},
	}}, texts)
}

func TestKeeperRewritesTheTextOfAnEntryAndOfItsDocument(t *testing.T) {
	h := newHarness(t)
	e := h.writeEntry(t, h.owner, fixed())

	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		return k.Rewrite(ctx, h.owner, records.Text{
			ID: e.ID, Kind: store.KindJournalEntry,
			Fields: map[string]string{records.FieldLine: "Changed how ServeMux matches patterns."},
		})
	}))

	e.Line = "Changed how ServeMux matches patterns."
	assert.Equal(t, []journal.Entry{e}, h.written(t, h.owner, session), "the why it was not given stays")
	d, ok := h.documents.get(e.ID)
	require.True(t, ok)
	assert.Equal(t, e.Line, d.FirstLine)
	assert.Equal(t, e.Line+"\n"+e.Why+"\nsrc/net/http/server.go src/net/http/server_test.go", d.Text)
	assert.Equal(t, e.CreatedAt, d.CreatedAt)

	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		return k.Rewrite(ctx, h.owner, records.Text{ID: e.ID, Fields: map[string]string{records.FieldWhy: "It was wrong."}})
	}))
	e.Why = "It was wrong."
	assert.Equal(t, []journal.Entry{e}, h.written(t, h.owner, session))
}

func TestKeeperRewritesNoEntryThePersonDoesNotHold(t *testing.T) {
	h := newHarness(t)
	e := h.writeEntry(t, h.owner, fixed())

	err := h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		return k.Rewrite(ctx, h.other, records.Text{ID: e.ID, Fields: map[string]string{records.FieldLine: "Gone."}})
	})

	require.ErrorIs(t, err, records.ErrNotFound)
	assert.Equal(t, []journal.Entry{e}, h.written(t, h.owner, session))
}

func TestKeeperGivesTheEntriesOfSessions(t *testing.T) {
	h := newHarness(t)
	e := h.writeEntry(t, h.owner, fixed())
	h.writeEntry(t, h.other, fixed())
	var ids []int64

	require.NoError(t, h.withKeeper(t, func(ctx context.Context, k records.Keeper) error {
		var err error
		ids, err = k.OfSessions(ctx, h.owner, []records.SessionKey{session})
		return err
	}))

	assert.Equal(t, []int64{e.ID}, ids)
}

func TestKeeperUndoesNothingItCannotIndex(t *testing.T) {
	h := newHarness(t)
	e := h.writeEntry(t, h.owner, fixed())
	h.documents.err = errFailure

	for name, call := range map[string]func(ctx context.Context, k records.Keeper) error{
		"restore": func(ctx context.Context, k records.Keeper) error {
			_, err := k.Restore(ctx, h.owner, records.Restored{
				Kind: store.KindJournalEntry, CreatedAt: restoredAt, Text: "Restored.", Genre: records.GenreChange,
			})
			return err
		},
		"delete": func(ctx context.Context, k records.Keeper) error {
			_, err := k.Delete(ctx, h.owner, e.ID)
			return err
		},
		"rewrite": func(ctx context.Context, k records.Keeper) error {
			return k.Rewrite(ctx, h.owner, records.Text{ID: e.ID, Fields: map[string]string{records.FieldLine: "Gone."}})
		},
	} {
		require.ErrorIs(t, h.withKeeper(t, call), errFailure, name)
	}

	assert.Equal(t, []journal.Entry{e}, h.written(t, h.owner, session), "each unit of work is undone")
}

func TestKeeperFailsWithItsEntries(t *testing.T) {
	entries := mocks.NewEntries(t)
	entries.EXPECT().Get(mock.Anything, int64(1), mock.Anything).Return(nil, errFailure)
	entries.EXPECT().Find(mock.Anything, int64(1), "", mock.Anything, "Restored.").Return(0, false, errFailure)
	entries.EXPECT().Add(mock.Anything, int64(2), mock.Anything).Return(0, errFailure)
	entries.EXPECT().Find(mock.Anything, int64(2), "", mock.Anything, "Restored.").Return(0, false, nil)
	entries.EXPECT().Get(mock.Anything, int64(2), []int64{5}).Return([]journal.Entry{fixed()}, nil)
	entries.EXPECT().Delete(mock.Anything, int64(2), int64(5)).Return(errFailure)
	entries.EXPECT().Update(mock.Anything, int64(2), mock.Anything).Return(errFailure)
	k := journal.NewKeeper(
		func(store.Tx) journal.Entries { return entries },
		func(store.Tx) search.Documents { return &fakeDocuments{docs: map[int64]document{}} },
	).Keeper(nil)
	ctx := t.Context()
	restored := records.Restored{Kind: store.KindJournalEntry, CreatedAt: restoredAt, Text: "Restored.", Genre: records.GenreChange}

	_, err := k.Get(ctx, 1, []int64{5})
	require.ErrorIs(t, err, errFailure)
	_, err = k.Texts(ctx, 1, []int64{5})
	require.ErrorIs(t, err, errFailure)
	_, err = k.Delete(ctx, 1, 5)
	require.ErrorIs(t, err, errFailure)
	require.ErrorIs(t, k.Rewrite(ctx, 1, records.Text{ID: 5}), errFailure)
	_, err = k.Restore(ctx, 1, restored)
	require.ErrorIs(t, err, errFailure)
	_, err = k.Restore(ctx, 2, restored)
	require.ErrorIs(t, err, errFailure)
	_, err = k.Delete(ctx, 2, 5)
	require.ErrorIs(t, err, errFailure)
	require.ErrorIs(t, k.Rewrite(ctx, 2, records.Text{ID: 5}), errFailure)
}
