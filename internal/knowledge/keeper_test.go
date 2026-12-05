package knowledge_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// keep runs fn with the keeper of the facts bound to a unit of work, which is kept when fn
// returns nil.
func (h *harness) keep(fn func(ctx context.Context, k records.Keeper) error) error {
	h.t.Helper()
	return h.store.WithTx(h.t.Context(), func(ctx context.Context, tx store.Tx) error {
		return fn(ctx, h.keeper.Keeper(tx))
	})
}

func TestTheKeeperOfTheFactsKeepsTheKindFact(t *testing.T) {
	h := newHarness(t)

	assert.Equal(t, store.KindFact, h.keeper.Kind)
}

func TestTheKeeperGetsAFactAsTheAgentReadsItInFull(t *testing.T) {
	h := newHarness(t)
	f := projectFact("The tests run with make test.")
	f.Sources, f.Origin = []int64{91002, 91003}, records.OriginSaidByUser
	f.State, f.ReplacedBy = records.StateReplaced, 88123
	id := h.addFact(h.owner, f)
	bare := knowledge.Fact{
		Statement: "Prefers small commits.", Place: records.Place{Level: records.LevelUser}, Nature: records.NaturePreference,
		Origin: records.OriginObserved, State: records.StateActive, CreatedAt: earlier,
	}
	other := h.addFact(h.owner, bare)
	theirs := h.addFact(h.other, f)

	var got []records.Record
	require.NoError(t, h.keep(func(ctx context.Context, k records.Keeper) error {
		var err error
		got, err = k.Get(ctx, h.owner, []int64{id, other, theirs})
		return err
	}))

	assert.ElementsMatch(t, []records.Record{
		{
			ID: id, Kind: store.KindFact, Level: records.LevelProject, Project: goProject, CreatedAt: earlier,
			Text: "The tests run with make test.\nWhy: A session saw it.\nNature: how it works. Origin: said by user.\n" +
				"Sources: #91002, #91003",
			State: records.StateReplaced, ReplacedBy: 88123,
		},
		{
			ID: other, Kind: store.KindFact, Level: records.LevelUser, CreatedAt: earlier,
			Text:  "Prefers small commits.\nNature: preference. Origin: observed.",
			State: records.StateActive,
		},
	}, got)
}

func TestTheKeeperRestoresAFactAsItComesWithItsDocument(t *testing.T) {
	h := newHarness(t)
	folder := project.Project{Key: "folder:notes", Name: "notes"}
	r := records.Restored{
		Kind: store.KindFact, Project: folder, Level: records.LevelOrganization,
		CreatedAt: time.Date(2025, 6, 1, 8, 0, 0, 0, time.FixedZone("CEST", 2*3600)),
		Text:      " Notes are kept in Markdown. ", Nature: records.NatureRule, Origin: records.OriginSaidByUser,
		State: records.StateContested, Why: "The user said so.",
	}

	var id, again int64
	require.NoError(t, h.keep(func(ctx context.Context, k records.Keeper) error {
		var err error
		if id, err = k.Restore(ctx, h.owner, r); err != nil {
			return err
		}
		again, err = k.Restore(ctx, h.owner, r)
		return err
	}))

	assert.Equal(t, id, again, "a fact restored twice is written once")
	assert.Equal(t, knowledge.Fact{
		ID: id, Statement: "Notes are kept in Markdown.", Place: records.Place{Level: records.LevelProject, Key: "folder:notes"},
		Project: folder, Nature: records.NatureRule, Origin: records.OriginSaidByUser, Why: "The user said so.",
		State: records.StateContested, CreatedAt: time.Date(2025, 6, 1, 6, 0, 0, 0, time.UTC),
	}, h.mustFact(h.owner, id))
	assert.Equal(t, search.Document{
		ID: id, Kind: store.KindFact, Project: "folder:notes", Level: records.LevelProject, State: records.StateContested,
		CreatedAt: time.Date(2025, 6, 1, 6, 0, 0, 0, time.UTC), Text: "Notes are kept in Markdown.\nThe user said so.",
		FirstLine: "Notes are kept in Markdown.",
	}, h.documentsOf(h.owner)[id].Document)
}

func TestTheKeeperRestoresAFactActiveUnlessItSaysOtherwise(t *testing.T) {
	h := newHarness(t)
	r := records.Restored{
		Kind: store.KindFact, Project: goProject, Level: records.LevelOrganization, CreatedAt: earlier,
		Text: "Every repository signs its commits.", Nature: records.NatureRule, Origin: records.OriginObserved,
	}
	replaced := r
	replaced.Text, replaced.State, replaced.ReplacedBy = "Commits were not signed.", records.StateReplaced, 1

	var active, old int64
	require.NoError(t, h.keep(func(ctx context.Context, k records.Keeper) error {
		var err error
		if active, err = k.Restore(ctx, h.owner, r); err != nil {
			return err
		}
		old, err = k.Restore(ctx, h.owner, replaced)
		return err
	}))

	f := h.mustFact(h.owner, active)
	assert.Equal(t, records.StateActive, f.State)
	assert.Equal(t, records.Place{Level: records.LevelOrganization, Key: "github.com/golang"}, f.Place)
	assert.True(t, h.documentsOf(h.owner)[active].Live)
	assert.Equal(t, int64(1), h.mustFact(h.owner, old).ReplacedBy)
	assert.False(t, h.documentsOf(h.owner)[old].Live)
}

func TestTheKeeperRestoresNothingButAFact(t *testing.T) {
	h := newHarness(t)

	err := h.keep(func(ctx context.Context, k records.Keeper) error {
		_, err := k.Restore(ctx, h.owner, records.Restored{Kind: store.KindThread, Text: "Pairing.", CreatedAt: earlier})
		return err
	})

	require.ErrorIs(t, err, records.ErrInvalidRestore)
}

func TestTheKeeperDeletesAFactWithItsDocumentAndGivesItsText(t *testing.T) {
	h := newHarness(t)
	id := h.addFact(h.owner, projectFact("The tests run with make test."))
	theirs := h.addFact(h.other, projectFact("The tests run with make test."))

	var got records.Text
	require.NoError(t, h.keep(func(ctx context.Context, k records.Keeper) error {
		var err error
		got, err = k.Delete(ctx, h.owner, id)
		return err
	}))

	assert.Equal(t, records.Text{
		ID: id, Kind: store.KindFact,
		Fields: map[string]string{"statement": "The tests run with make test.", "why": "A session saw it."},
	}, got)
	_, ok := h.fact(h.owner, id)
	assert.False(t, ok)
	assert.Empty(t, h.documentsOf(h.owner))
	for _, missing := range []int64{id, theirs} {
		err := h.keep(func(ctx context.Context, k records.Keeper) error {
			_, err := k.Delete(ctx, h.owner, missing)
			return err
		})
		require.ErrorIs(t, err, records.ErrNotFound)
	}
	assert.Len(t, h.documentsOf(h.other), 1)
}

func TestTheKeeperGivesTheTextsOfTheFactsOfThePerson(t *testing.T) {
	h := newHarness(t)
	id := h.addFact(h.owner, projectFact("The tests run with make test."))
	theirs := h.addFact(h.other, projectFact("The tests run with go test."))

	var got []records.Text
	var sessions []int64
	require.NoError(t, h.keep(func(ctx context.Context, k records.Keeper) error {
		var err error
		if got, err = k.Texts(ctx, h.owner, []int64{id, theirs}); err != nil {
			return err
		}
		sessions, err = k.OfSessions(ctx, h.owner, []records.SessionKey{session})
		return err
	}))

	require.Len(t, got, 1)
	assert.Equal(t, id, got[0].ID)
	assert.Equal(t, "The tests run with make test.", got[0].Fields["statement"])
	assert.Empty(t, sessions, "a fact belongs to no session")
}

func TestTheKeeperRewritesTheFieldsItIsGivenAndTheDocument(t *testing.T) {
	h := newHarness(t)
	id := h.addFact(h.owner, projectFact("The tests run with make test on the laptop."))

	require.NoError(t, h.keep(func(ctx context.Context, k records.Keeper) error {
		return k.Rewrite(ctx, h.owner, records.Text{
			ID: id, Kind: store.KindFact, Fields: map[string]string{"statement": "The tests run with make test."},
		})
	}))

	f := h.mustFact(h.owner, id)
	assert.Equal(t, "The tests run with make test.", f.Statement)
	assert.Equal(t, "A session saw it.", f.Why)
	doc := h.documentsOf(h.owner)[id]
	assert.Equal(t, "The tests run with make test.\nA session saw it.", doc.Text)
	assert.Equal(t, 2, doc.Puts)

	err := h.keep(func(ctx context.Context, k records.Keeper) error {
		return k.Rewrite(ctx, h.other, records.Text{ID: id, Kind: store.KindFact, Fields: map[string]string{"why": "x"}})
	})
	require.ErrorIs(t, err, records.ErrNotFound)
}

func TestTheKeeperFailsWithItsDocuments(t *testing.T) {
	h := newHarness(t)
	id := h.addFact(h.owner, projectFact("The tests run with make test."))
	_, err := h.db.ExecContext(t.Context(), "DROP TABLE test_documents")
	require.NoError(t, err)

	calls := map[string]func(ctx context.Context, k records.Keeper) error{
		"restore": func(ctx context.Context, k records.Keeper) error {
			_, err := k.Restore(ctx, h.owner, records.Restored{
				Kind: store.KindFact, Level: records.LevelUser, CreatedAt: earlier, Text: "A fact.",
				Nature: records.NatureRule, Origin: records.OriginObserved,
			})
			return err
		},
		"delete": func(ctx context.Context, k records.Keeper) error {
			_, err := k.Delete(ctx, h.owner, id)
			return err
		},
		"rewrite": func(ctx context.Context, k records.Keeper) error {
			return k.Rewrite(ctx, h.owner, records.Text{ID: id, Fields: map[string]string{"why": ""}})
		},
	}
	for name, call := range calls {
		require.Error(t, h.keep(call), name)
	}
	h.mustFact(h.owner, id)
}
