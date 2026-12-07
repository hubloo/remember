package knowledge_test

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// verdict is the answer of the merging.
func verdict(outcome string, id int64) map[string]string {
	v := map[string]string{"outcome": outcome, "id": ""}
	if id != 0 {
		v["id"] = strconv.FormatInt(id, 10)
	}
	return v
}

func TestADraftWithoutCandidateIsWrittenActiveWithoutAskingTheModel(t *testing.T) {
	h := newHarness(t)
	elsewhere := projectFact("The tools have their own release.")
	elsewhere.Place, elsewhere.Project = records.PlaceIn(records.LevelProject, toolsRepo), toolsRepo
	h.addFact(h.owner, elsewhere)
	h.addFact(h.other, projectFact("The tests of someone else run with make."))
	d := draftOf("The tests need a build of the runtime first.", records.OriginObserved, 91002)
	row := h.addDraft(h.owner, d)

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	assert.Empty(t, h.model.asked())
	assert.Equal(t, []string{d.Statement}, h.searcher.asked)
	_, err := h.draft(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
	ids := h.active(h.owner, d.Place)
	require.Len(t, ids, 1)
	got := h.mustFact(h.owner, ids[0])
	assert.Equal(t, knowledge.Fact{
		ID: ids[0], Statement: d.Statement, Place: d.Place, Project: goProject, Nature: d.Nature, Origin: d.Origin,
		Why: d.Why, Sources: []int64{91002}, State: records.StateActive, CreatedAt: d.CreatedAt,
	}, got)
	doc := h.documentsOf(h.owner)[ids[0]]
	assert.Equal(t, search.Document{
		ID: ids[0], Kind: store.KindFact, Project: goProject.Key, Organization: goProject.Organization,
		Level: records.LevelProject, State: records.StateActive, CreatedAt: d.CreatedAt,
		Text: d.Statement + "\n" + d.Why, FirstLine: d.Statement, Live: true,
	}, doc.Document)
}

func TestTheMergingSeesTheNewFactAndItsCandidates(t *testing.T) {
	h := newHarness(t)
	older := h.addFact(h.owner, projectFact("The tests run with make test."))
	contested := projectFact("The tests run with go test.")
	contested.State, contested.Origin = records.StateContested, records.OriginSaidByUser
	newer := h.addFact(h.owner, contested)
	replaced := projectFact("The tests ran with a script.")
	replaced.State = records.StateReplaced
	h.addFact(h.owner, replaced)
	row := h.addDraft(h.owner, draftOf("The tests run with make check.", records.OriginInferred))
	h.model.answer(verdict("new", 0))

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	asked := h.model.asked()
	require.Len(t, asked, 1)
	assert.Equal(t, knowledge.MergingSystem, asked[0].System)
	assert.Equal(t, h.owner, asked[0].Person, "the work of the person of the draft")
	assert.JSONEq(t, `{"type":"object","properties":{`+
		`"outcome":{"type":"string","enum":["new","known","replaces","contradicts"]},"id":{"type":"string"}},`+
		`"required":["outcome","id"],"additionalProperties":false}`, string(asked[0].Schema))
	assert.Equal(t, map[string]any{
		"new": map[string]any{
			"statement": "The tests run with make check.", "why": "A session met it.", "nature": "pitfall",
			"origin": "inferred",
		},
		"candidates": []any{
			map[string]any{
				"id": strconv.FormatInt(newer, 10), "statement": "The tests run with go test.", "why": "A session saw it.",
				"origin": "said-by-user", "state": "contested", "date": "2026-12-03",
			},
			map[string]any{
				"id": strconv.FormatInt(older, 10), "statement": "The tests run with make test.", "why": "A session saw it.",
				"origin": "observed", "state": "active", "date": "2026-12-03",
			},
		},
	}, input(t, asked[0]))
	assert.Len(t, h.active(h.owner, records.PlaceIn(records.LevelProject, goProject)), 2)
}

func TestTheCandidatesAreTheFactsOfThePlaceTheSearchFinds(t *testing.T) {
	h := newHarness(t)
	elsewhere := projectFact("The tools run their tests with go test.")
	elsewhere.Place, elsewhere.Project = records.PlaceIn(records.LevelProject, toolsRepo), toolsRepo
	replaced := projectFact("The tests ran with a script.")
	replaced.State = records.StateReplaced
	hits := []search.Hit{
		{Document: search.Document{ID: h.addFact(h.owner, elsewhere)}},
		{Document: search.Document{ID: h.addFact(h.owner, replaced)}},
		{Document: search.Document{ID: h.addFact(h.other, projectFact("The tests run with make test."))}},
		{Document: search.Document{ID: 999999}},
	}
	var want []any
	for i := range knowledge.Candidates + 1 {
		same := h.addFact(h.owner, projectFact("The tests run with make test, way "+strconv.Itoa(i)+"."))
		hits = append(hits, search.Hit{Document: search.Document{ID: same}}, search.Hit{Document: search.Document{ID: same}})
		if i < knowledge.Candidates {
			want = append(want, strconv.FormatInt(same, 10))
		}
	}
	h.searcher.hits = hits
	row := h.addDraft(h.owner, draftOf("The tests run with make check.", records.OriginObserved))
	h.model.answer(verdict("new", 0))

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	asked := h.model.asked()
	require.Len(t, asked, 1)
	candidates, _ := input(t, asked[0])["candidates"].([]any)
	var got []any
	for _, c := range candidates {
		got = append(got, c.(map[string]any)["id"])
	}
	assert.Equal(t, want, got, "the facts of the place, active or contested, in the order of the search, once each")
}

func TestAKnownFactGainsTheSourcesOfTheDraftAndNothingIsWritten(t *testing.T) {
	h := newHarness(t)
	known := projectFact("The tests run with make test.")
	known.Sources = []int64{91001}
	id := h.addFact(h.owner, known)
	row := h.addDraft(h.owner, draftOf("Tests: make test.", records.OriginObserved, 91002, 91001))
	h.model.answer(verdict("known", id))

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	assert.Equal(t, []int64{id}, h.active(h.owner, known.Place))
	assert.Equal(t, []int64{91001, 91002}, h.mustFact(h.owner, id).Sources)
	_, err := h.draft(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
}

func TestAKnownContestedFactIsActiveAgain(t *testing.T) {
	h := newHarness(t)
	contested := projectFact("The tests run with make test.")
	contested.State = records.StateContested
	id := h.addFact(h.owner, contested)
	row := h.addDraft(h.owner, draftOf("Tests: make test.", records.OriginObserved))
	h.model.answer(verdict("known", id))

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	assert.Equal(t, records.StateActive, h.mustFact(h.owner, id).State)
	doc := h.documentsOf(h.owner)[id]
	assert.True(t, doc.Live)
	assert.Equal(t, records.StateActive, doc.State)
	assert.Empty(t, h.mustFact(h.owner, id).Sources, "a draft without sources gives none")
}

func TestAFactThatReplacesAnotherIsWrittenAndTheOtherReplaced(t *testing.T) {
	h := newHarness(t)
	old := h.addFact(h.owner, projectFact("The tests run with make test."))
	d := draftOf("The tests run with colony test.", records.OriginObserved)
	row := h.addDraft(h.owner, d)
	h.model.answer(verdict("replaces", old))

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	ids := h.active(h.owner, d.Place)
	require.Len(t, ids, 1)
	assert.NotEqual(t, old, ids[0])
	replaced := h.mustFact(h.owner, old)
	assert.Equal(t, records.StateReplaced, replaced.State)
	assert.Equal(t, ids[0], replaced.ReplacedBy)
	doc := h.documentsOf(h.owner)[old]
	assert.False(t, doc.Live)
	assert.Equal(t, records.StateReplaced, doc.State)
}

func TestWhatTheUserSaidStandsAgainstWhatWasObservedOrInferred(t *testing.T) {
	cases := []struct {
		name      string
		verdict   string
		old, new  records.Origin
		replaced  bool
		contested bool
	}{
		{"replaces an observed fact", "replaces", records.OriginObserved, records.OriginInferred, true, false},
		{"replaces a fact said by the user, said by the user", "replaces", records.OriginSaidByUser, records.OriginSaidByUser, true, false},
		{"replaces a fact said by the user, observed", "replaces", records.OriginSaidByUser, records.OriginObserved, false, false},
		{"contradicts, said by the user", "contradicts", records.OriginObserved, records.OriginSaidByUser, true, false},
		{"contradicts a fact said by the user, said by the user", "contradicts", records.OriginSaidByUser, records.OriginSaidByUser, true, false},
		{"contradicts, observed", "contradicts", records.OriginObserved, records.OriginObserved, false, true},
		{"contradicts a fact said by the user, inferred", "contradicts", records.OriginSaidByUser, records.OriginInferred, false, false},
		{"contradicts a fact said by the user, observed", "contradicts", records.OriginSaidByUser, records.OriginObserved, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			f := projectFact("The tests run with make test.")
			f.Origin = c.old
			old := h.addFact(h.owner, f)
			d := draftOf("The tests run with colony test.", c.new, 91002)
			row := h.addDraft(h.owner, d)
			h.model.answer(verdict(c.verdict, old))

			require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

			_, err := h.draft(h.owner, row)
			require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
			got := h.mustFact(h.owner, old)
			docs := h.documentsOf(h.owner)
			if !c.replaced && !c.contested {
				assert.Len(t, docs, 1, "the guess is dropped")
				assert.Equal(t, records.StateActive, got.State)
				assert.Empty(t, got.Sources, "as known, without its sources")
				assert.Equal(t, 1, docs[old].Puts)
				return
			}
			require.Len(t, docs, 2)
			var written knowledge.Fact
			for id := range docs {
				if id != old {
					written = h.mustFact(h.owner, id)
				}
			}
			switch {
			case c.replaced:
				assert.Equal(t, records.StateReplaced, got.State)
				assert.Equal(t, written.ID, got.ReplacedBy)
				assert.Equal(t, records.StateActive, written.State)
			case c.contested:
				assert.Equal(t, records.StateContested, got.State)
				assert.Zero(t, got.ReplacedBy)
				assert.Equal(t, records.StateContested, written.State)
				assert.False(t, docs[old].Live)
				assert.Equal(t, records.StateContested, docs[old].State)
				assert.False(t, docs[written.ID].Live)
			}
		})
	}
}

func TestAFactThatContradictsAContestedOneLeavesItContested(t *testing.T) {
	h := newHarness(t)
	f := projectFact("The tests run with make test.")
	f.State = records.StateContested
	old := h.addFact(h.owner, f)
	row := h.addDraft(h.owner, draftOf("The tests run with go test.", records.OriginObserved))
	h.model.answer(verdict("contradicts", old))

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	assert.Equal(t, records.StateContested, h.mustFact(h.owner, old).State)
	assert.Equal(t, 1, h.documentsOf(h.owner)[old].Puts, "its document is left as it was")
}

func TestAnIDTheMergingWasNotGivenIsIgnored(t *testing.T) {
	for name, answer := range map[string]func(old, theirs int64) map[string]string{
		"an id of someone else": func(_, theirs int64) map[string]string { return verdict("replaces", theirs) },
		"no id":                 func(int64, int64) map[string]string { return verdict("known", 0) },
		"words":                 func(int64, int64) map[string]string { return map[string]string{"outcome": "known", "id": "the first"} },
		"new with an id":        func(old, _ int64) map[string]string { return verdict("new", old) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			old := h.addFact(h.owner, projectFact("The tests run with make test."))
			theirs := h.addFact(h.other, projectFact("The tests run with make test."))
			d := draftOf("The tests need the runtime built.", records.OriginObserved)
			row := h.addDraft(h.owner, d)
			h.model.answer(answer(old, theirs))

			require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

			assert.Len(t, h.active(h.owner, d.Place), 2, "the draft is new")
			assert.Equal(t, records.StateActive, h.mustFact(h.owner, old).State)
			assert.Equal(t, records.StateActive, h.mustFact(h.other, theirs).State)
		})
	}
}

func TestAMergeWritesTheSourcesTheDraftHasWhenItIsWritten(t *testing.T) {
	h := newHarness(t)
	h.addFact(h.owner, projectFact("The tests run with make test."))
	d := draftOf("The tests run with colony test.", records.OriginObserved, 91002, 91003)
	row := h.addDraft(h.owner, d)
	h.model.add(answer{text: `{"outcome":"new","id":""}`, before: func(context.Context) {
		h.write(func(ctx context.Context, tx store.Tx) {
			require.NoError(t, h.drafts(tx).DropSource(ctx, h.owner, 91002))
		})
	}})

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	active := h.active(h.owner, d.Place)
	require.Len(t, active, 2)
	assert.Equal(t, []int64{91003}, h.mustFact(h.owner, slices.Max(active)).Sources,
		"an entry forgotten while the model judged is not brought back")
}

func TestAMergeWritesNothingForADraftGoneOrChangedWhileTheModelJudgesIt(t *testing.T) {
	cases := map[string]struct {
		change func(h *harness, row int64)
		is     error
	}{
		"deleted": {func(h *harness, row int64) {
			h.write(func(ctx context.Context, tx store.Tx) {
				require.NoError(t, h.drafts(tx).Delete(ctx, h.owner, row))
			})
		}, knowledge.ErrDraftNotFound},
		"rewritten": {func(h *harness, row int64) {
			_, err := h.db.ExecContext(t.Context(), "UPDATE drafts SET statement = 'The tests run.' WHERE id = ?", row)
			require.NoError(t, err)
		}, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.addFact(h.owner, projectFact("The tests run with make test."))
			row := h.addDraft(h.owner, draftOf("The tests run with colony test.", records.OriginObserved))
			h.model.add(answer{text: `{"outcome":"new","id":""}`, before: func(context.Context) { c.change(h, row) }})

			err := h.mem.Merge(t.Context(), h.owner, row)

			require.Error(t, err)
			if c.is != nil {
				require.ErrorIs(t, err, c.is)
			} else {
				_, err := h.draft(h.owner, row)
				require.NoError(t, err, "a draft rewritten is merged again")
			}
			assert.Len(t, h.documentsOf(h.owner), 1)
		})
	}
}

func TestAFactGoneWhileTheModelJudgesMakesTheDraftNew(t *testing.T) {
	h := newHarness(t)
	old := h.addFact(h.owner, projectFact("The tests run with make test."))
	d := draftOf("The tests run with colony test.", records.OriginObserved)
	row := h.addDraft(h.owner, d)
	h.model.add(answer{text: `{"outcome":"replaces","id":"` + strconv.FormatInt(old, 10) + `"}`, before: func(context.Context) {
		h.write(func(ctx context.Context, tx store.Tx) {
			require.NoError(t, h.facts(tx).Delete(ctx, h.owner, old))
		})
	}})

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	assert.Len(t, h.active(h.owner, d.Place), 1)
	_, ok := h.fact(h.owner, old)
	assert.False(t, ok)
}

func TestAMergeThatFailsKeepsItsDraft(t *testing.T) {
	cases := map[string]struct {
		answer answer
		is     error
	}{
		"the model cannot be reached": {answer{err: model.ErrUnavailable}, model.ErrUnavailable},
		"an answer that is not json":  {answer{text: "replaces 12"}, model.ErrFailed},
		"an outcome it does not know": {answer{text: `{"outcome":"merges","id":""}`}, model.ErrFailed},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.addFact(h.owner, projectFact("The tests run with make test."))
			row := h.addDraft(h.owner, draftOf("The tests run with colony test.", records.OriginObserved))
			h.model.add(c.answer)

			err := h.mem.Merge(t.Context(), h.owner, row)

			require.ErrorIs(t, err, c.is)
			assert.NotContains(t, err.Error(), "replaces 12")
			assert.NotContains(t, err.Error(), "merges")
			_, err = h.draft(h.owner, row)
			require.NoError(t, err)
			assert.Len(t, h.documentsOf(h.owner), 1)
		})
	}
}

func TestAMergeFailsWithTheSearch(t *testing.T) {
	h := newHarness(t)
	h.searcher.err = errFailure
	row := h.addDraft(h.owner, draftOf("The tests run with colony test.", records.OriginObserved))

	err := h.mem.Merge(t.Context(), h.owner, row)

	require.ErrorIs(t, err, errFailure)
	_, err = h.draft(h.owner, row)
	require.NoError(t, err)
}

func TestADraftMergedAlreadyIsNotFound(t *testing.T) {
	h := newHarness(t)
	row := h.addDraft(h.owner, draftOf("The tests run with colony test.", records.OriginObserved))
	require.NoError(t, h.mem.Merge(t.Context(), h.owner, row))

	require.ErrorIs(t, h.mem.Merge(t.Context(), h.owner, row), knowledge.ErrDraftNotFound)
	require.ErrorIs(t, h.mem.Merge(t.Context(), h.other, row), knowledge.ErrDraftNotFound)
}

func TestTheMergesOfAPersonWaitForRememberAndThoseOfOthersDoNot(t *testing.T) {
	h := newHarness(t)
	h.addFact(h.owner, projectFact("The tests run with make test."))
	mine := h.addDraft(h.owner, draftOf("The tests run with make check.", records.OriginObserved))
	theirs := h.addDraft(h.other, draftOf("The tests run with make check.", records.OriginObserved))
	merging, release := make(chan struct{}), make(chan struct{})
	h.model.answer(map[string]string{"level": "project", "nature": "rule"})
	h.model.add(answer{text: `{"outcome":"new","id":""}`, before: func(context.Context) {
		close(merging)
		<-release
	}})
	remembered := make(chan error, 1)
	go func() {
		_, err := h.mem.Remember(t.Context(), h.owner, knowledge.Statement{
			Project: goProject, Statement: "The tests run with make test -race.",
		})
		remembered <- err
	}()
	<-merging

	// Its turn taken, a merge of the same person can only wait: one whose ctx has ended gives up.
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	err := h.mem.Merge(ended, h.owner, mine)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, h.mem.Merge(t.Context(), h.other, theirs))
	close(release)

	require.NoError(t, <-remembered)
	_, err = h.draft(h.owner, mine)
	require.NoError(t, err, "the merge that gave up left its draft")
}

func TestAMergeWhoseIndexFailsWritesNothing(t *testing.T) {
	cases := map[string]struct {
		verdict string
		state   records.State
		// dropTable fails every write of the index; otherwise the document of the old fact alone is
		// missing.
		dropTable bool
	}{
		"new":                       {verdict: "new", state: records.StateActive, dropTable: true},
		"known, contested":          {verdict: "known", state: records.StateContested},
		"replaces":                  {verdict: "replaces", state: records.StateActive},
		"contradicts, observed":     {verdict: "contradicts", state: records.StateActive},
		"replaces, put of the fact": {verdict: "replaces", state: records.StateActive, dropTable: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			f := projectFact("The tests run with make test.")
			f.State = c.state
			old := h.addFact(h.owner, f)
			h.searcher.hits = []search.Hit{{Document: search.Document{ID: old}}}
			row := h.addDraft(h.owner, draftOf("The tests run with colony test.", records.OriginObserved))
			h.model.answer(verdict(c.verdict, old))
			var err error
			if c.dropTable {
				_, err = h.db.ExecContext(t.Context(), "DROP TABLE test_documents")
			} else {
				_, err = h.db.ExecContext(t.Context(), "DELETE FROM test_documents WHERE id = ?", old)
			}
			require.NoError(t, err)

			require.Error(t, h.mem.Merge(t.Context(), h.owner, row))

			_, err = h.draft(h.owner, row)
			require.NoError(t, err)
			assert.Equal(t, c.state, h.mustFact(h.owner, old).State)
			ids := h.active(h.owner, f.Place)
			if c.state == records.StateActive {
				assert.Equal(t, []int64{old}, ids)
			} else {
				assert.Empty(t, ids)
			}
		})
	}
}
