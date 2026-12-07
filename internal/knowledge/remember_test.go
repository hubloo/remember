package knowledge_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// placed is the answer of the placing.
func placed(level records.Level, nature records.Nature) map[string]string {
	return map[string]string{"level": string(level), "nature": string(nature)}
}

func TestRememberPlacesTheStatementAndWritesItSaidByTheUser(t *testing.T) {
	h := newHarness(t)
	h.model.answer(placed(records.LevelOrganization, records.NatureRule))

	got, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "  Every repository signs its commits. ", Why: " The checks refuse the others.\n",
	})

	require.NoError(t, err)
	assert.Equal(t, knowledge.OutcomeNew, got.Outcome)
	assert.Zero(t, got.Replaced)
	assert.Equal(t, knowledge.Fact{
		ID: got.ID, Statement: "Every repository signs its commits.",
		Place:   records.Place{Level: records.LevelOrganization, Key: "github.com/golang"},
		Project: goProject, Nature: records.NatureRule, Origin: records.OriginSaidByUser,
		Why: "The checks refuse the others.", State: records.StateActive, CreatedAt: now,
	}, h.mustFact(h.owner, got.ID))
	doc := h.documentsOf(h.owner)[got.ID]
	assert.Equal(t, "github.com/golang", doc.Organization)
	assert.Equal(t, records.LevelOrganization, doc.Level)
	asked := h.model.asked()
	require.Len(t, asked, 1, "without a candidate, the merging is not asked")
	assert.Equal(t, knowledge.PlacingSystem, asked[0].System)
	assert.Equal(t, h.owner, asked[0].Person, "the work of the person who remembers")
	assert.NotEmpty(t, asked[0].Schema)
	assert.Equal(t, map[string]any{
		"statement": "Every repository signs its commits.", "why": "The checks refuse the others.",
		"project": map[string]any{"key": "github.com/golang/go", "name": "go"}, "organization": "github.com/golang",
	}, input(t, asked[0]))
}

func TestRememberOutsideAnyProjectWritesAFactOfTheUser(t *testing.T) {
	h := newHarness(t)
	h.model.answer(placed(records.LevelProject, records.NaturePreference))

	got, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{Statement: "Prefers small commits."})

	require.NoError(t, err)
	f := h.mustFact(h.owner, got.ID)
	assert.Equal(t, records.Place{Level: records.LevelUser}, f.Place)
	assert.Equal(t, project.Project{}, f.Project)
	assert.Equal(t, map[string]any{
		"statement": "Prefers small commits.", "why": "", "project": nil, "organization": "",
	}, input(t, h.model.asked()[0]))
}

func TestRememberAnswersAFactKnownAlready(t *testing.T) {
	h := newHarness(t)
	known := projectFact("The tests run with make test.")
	id := h.addFact(h.owner, known)
	h.model.answer(placed(records.LevelProject, records.NatureHowItWorks))
	h.model.answer(verdict("known", id))

	got, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "Tests: make test.",
	})

	require.NoError(t, err)
	assert.Equal(t, knowledge.Remembered{Outcome: knowledge.OutcomeKnown, ID: id}, got)
	assert.Equal(t, []int64{id}, h.active(h.owner, known.Place))
	assert.Equal(t, []jobs.Priority{jobs.PriorityRemember, jobs.PriorityRemember}, h.model.prioritiesAsked(),
		"the agent waits for the placing and the merging")
}

func TestRememberReplacesWhatItContradicts(t *testing.T) {
	h := newHarness(t)
	f := projectFact("The tests run with make test.")
	f.Origin = records.OriginSaidByUser
	old := h.addFact(h.owner, f)
	h.model.answer(placed(records.LevelProject, records.NatureHowItWorks))
	h.model.answer(verdict("contradicts", old))

	got, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "The tests run with colony test.",
	})

	require.NoError(t, err)
	assert.Equal(t, knowledge.OutcomeReplaced, got.Outcome)
	assert.Equal(t, old, got.Replaced)
	assert.Equal(t, []int64{got.ID}, h.active(h.owner, f.Place))
	assert.Equal(t, got.ID, h.mustFact(h.owner, old).ReplacedBy)
}

func TestRememberReplacesTheFactItNamesWithoutAskingTheMerging(t *testing.T) {
	h := newHarness(t)
	f := projectFact("The tests run with make test.")
	f.Origin = records.OriginSaidByUser
	old := h.addFact(h.owner, f)
	user := projectFact("Prefers make.")
	user.Place, user.Nature = records.Place{Level: records.LevelUser}, records.NaturePreference
	h.addFact(h.owner, user)
	h.model.answer(placed(records.LevelProject, records.NatureHowItWorks))

	got, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "The tests run with colony test.", Replaces: old,
	})

	require.NoError(t, err)
	assert.Equal(t, knowledge.OutcomeReplaced, got.Outcome)
	assert.Equal(t, old, got.Replaced)
	assert.Len(t, h.model.asked(), 1, "the placing alone")
	assert.Empty(t, h.searcher.asked)
	replaced := h.mustFact(h.owner, old)
	assert.Equal(t, records.StateReplaced, replaced.State)
	assert.Equal(t, got.ID, replaced.ReplacedBy)
	assert.False(t, h.documentsOf(h.owner)[old].Live)
	assert.Equal(t, records.OriginSaidByUser, h.mustFact(h.owner, got.ID).Origin)
}

func TestRememberWritesNothingForAReplacesThatNamesNoFactOfThePerson(t *testing.T) {
	h := newHarness(t)
	theirs := h.addFact(h.other, projectFact("The tests run with make test."))
	theirThread := h.addRecord(h.other, store.KindThread, session, map[string]string{"subject": "Tests.", "text": "Speed them up."})
	forgotten := h.addRecord(h.owner, store.KindThread, session, map[string]string{"subject": "Tests.", "text": "Speed them up."})
	_, err := h.mem.Forget(t.Context(), h.owner, forgotten)
	require.NoError(t, err)

	for _, id := range []int64{theirs, theirThread, forgotten, 999999} {
		_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
			Project: goProject, Statement: "The tests run with colony test.", Replaces: id,
		})
		require.ErrorIs(t, err, knowledge.ErrFactNotFound, id)
		_, notAFact := errors.AsType[*knowledge.NotAFactError](err)
		assert.False(t, notAFact, "%d says nothing of what it names", id)
	}

	assert.Empty(t, h.model.asked())
	assert.Empty(t, h.documentsOf(h.owner))
	assert.Equal(t, records.StateActive, h.mustFact(h.other, theirs).State)
}

func TestRememberWritesNothingForAReplacesThatNamesARecordOfAnotherKind(t *testing.T) {
	h := newHarness(t)
	ids := map[store.Kind]int64{
		store.KindJournalEntry:   h.addRecord(h.owner, store.KindJournalEntry, session, map[string]string{"line": "Ran the tests.", "why": ""}),
		store.KindSessionSummary: h.addRecord(h.owner, store.KindSessionSummary, session, map[string]string{"text": "Ran the tests."}),
		store.KindThread:         h.addRecord(h.owner, store.KindThread, session, map[string]string{"subject": "Tests.", "text": "Speed them up."}),
	}

	for kind, id := range ids {
		_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
			Project: goProject, Statement: "The tests run with colony test.", Replaces: id,
		})

		require.ErrorIs(t, err, knowledge.ErrFactNotFound, kind)
		notAFact, ok := errors.AsType[*knowledge.NotAFactError](err)
		require.True(t, ok, kind)
		assert.Equal(t, knowledge.NotAFactError{ID: id, Kind: kind}, *notAFact)
		_, _, held := h.record(h.owner, id)
		assert.True(t, held, kind)
	}

	assert.Empty(t, h.model.asked())
	assert.Empty(t, h.documentsOf(h.owner))
}

func TestRememberRefusesToReplaceAFactReplacedAlready(t *testing.T) {
	h := newHarness(t)
	f := projectFact("The tests run with make test.")
	f.State, f.ReplacedBy = records.StateReplaced, 88123
	old := h.addFact(h.owner, f)

	_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "The tests run with colony test.", Replaces: old,
	})

	require.ErrorIs(t, err, knowledge.ErrFactReplaced)
	assert.Empty(t, h.model.asked())
	assert.Equal(t, int64(88123), h.mustFact(h.owner, old).ReplacedBy)
}

func TestRememberRefusesAFactReplacedWhileItIsPlaced(t *testing.T) {
	h := newHarness(t)
	old := h.addFact(h.owner, projectFact("The tests run with make test."))
	h.model.add(answer{text: `{"level":"project","nature":"rule"}`, before: func(context.Context) {
		h.write(func(ctx context.Context, tx store.Tx) {
			require.NoError(t, h.facts(tx).SetState(ctx, h.owner, old, records.StateReplaced, 88123))
		})
	}})

	_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "The tests run with colony test.", Replaces: old,
	})

	require.ErrorIs(t, err, knowledge.ErrFactReplaced)
	assert.Len(t, h.documentsOf(h.owner), 1)
}

func TestRememberWritesNothingForAFactForgottenWhileItIsPlaced(t *testing.T) {
	h := newHarness(t)
	old := h.addFact(h.owner, projectFact("The tests run with make test."))
	h.model.add(answer{text: `{"level":"project","nature":"rule"}`, before: func(ctx context.Context) {
		_, err := h.mem.Forget(ctx, h.owner, old)
		require.NoError(t, err)
	}})

	_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "The tests run with colony test.", Replaces: old,
	})

	require.ErrorIs(t, err, knowledge.ErrFactNotFound)
	assert.Empty(t, h.documentsOf(h.owner))
}

func TestRememberRefusesAnEmptyStatement(t *testing.T) {
	h := newHarness(t)

	_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{Project: goProject, Statement: " \n\t"})

	require.ErrorIs(t, err, knowledge.ErrEmptyStatement)
	assert.Empty(t, h.model.asked())
}

func TestRememberFailsWithAPlacingOutsideItsSchema(t *testing.T) {
	for name, text := range map[string]string{
		"not json":          "project, rule",
		"a level unknown":   `{"level":"team","nature":"rule"}`,
		"a nature unknown":  `{"level":"project","nature":"gossip"}`,
		"the model refuses": "",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			a := answer{text: text}
			if text == "" {
				a.err = model.ErrRefused
			}
			h.model.add(a)

			_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
				Project: goProject, Statement: "The tests run with colony test.",
			})

			require.Error(t, err)
			if text != "" {
				require.ErrorIs(t, err, model.ErrFailed)
				for _, word := range []string{"team", "gossip", "rule"} {
					assert.NotContains(t, err.Error(), word, "an error says nothing of the answer")
				}
			}
			assert.Empty(t, h.documentsOf(h.owner))
		})
	}
}

func TestRememberFailsWhenItsMergeFails(t *testing.T) {
	h := newHarness(t)
	h.model.answer(placed(records.LevelProject, records.NatureRule))
	h.searcher.err = errFailure

	_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
		Project: goProject, Statement: "The tests run with colony test.",
	})

	require.ErrorIs(t, err, errFailure)
}
