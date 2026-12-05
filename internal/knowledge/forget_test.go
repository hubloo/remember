package knowledge_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// memoryOfTwoSessions is the memory of the owner after two sessions: the entries, the summary and
// the thread of each, and the facts and the drafts that came from their entries.
type memoryOfTwoSessions struct {
	firstEntry, secondEntry, firstSummary, thread int64
	otherEntry, otherSummary                      int64
	bothSources, secondSource, noSource, replaced int64
	// draft came from the second entry and the other one, secondDraft from the second alone.
	draft, secondDraft int64
}

func twoSessions(h *harness) memoryOfTwoSessions {
	h.t.Helper()
	var m memoryOfTwoSessions
	entry := func(s records.SessionKey, line string) int64 {
		return h.addRecord(h.owner, store.KindJournalEntry, s, map[string]string{"line": line, "why": "Asked by the user."})
	}
	m.firstEntry = entry(session, "Moved the socket out of /tmp.")
	m.secondEntry = entry(session, "Added the recap.")
	m.firstSummary = h.addRecord(h.owner, store.KindSessionSummary, session, map[string]string{"text": "Moved the socket."})
	m.thread = h.addRecord(h.owner, store.KindThread, session, map[string]string{"subject": "Pairing", "text": "It fails."})
	m.otherEntry = entry(another, "Checked the socket.")
	m.otherSummary = h.addRecord(h.owner, store.KindSessionSummary, another, map[string]string{"text": "Checked it."})
	h.addRecord(h.other, store.KindSessionSummary, session, map[string]string{"text": "Someone else's."})
	both := projectFact("The socket lives in the data folder.")
	both.Sources = []int64{m.firstEntry, m.otherEntry}
	m.bothSources = h.addFact(h.owner, both)
	second := projectFact("The recap is built on request.")
	second.Sources = []int64{m.secondEntry}
	m.secondSource = h.addFact(h.owner, second)
	m.noSource = h.addFact(h.owner, projectFact("The server keeps one database."))
	old := projectFact("The socket lived in /tmp.")
	old.State, old.ReplacedBy = records.StateReplaced, m.bothSources
	m.replaced = h.addFact(h.owner, old)
	m.draft = h.addDraft(h.owner, draftOf("The recap lists the open threads.", records.OriginObserved, m.secondEntry, m.otherEntry))
	m.secondDraft = h.addDraft(h.owner, draftOf("The recap is cached.", records.OriginObserved, m.secondEntry))
	return m
}

func TestForgettingAnEntryRewritesItsFactsAndTheSummariesOfItsSession(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)

	got, err := h.mem.Forget(t.Context(), h.owner, m.firstEntry)

	require.NoError(t, err)
	assert.Equal(t, knowledge.Forgotten{ID: m.firstEntry, Rewritten: []int64{m.firstSummary, m.bothSources}}, got)
	_, _, ok := h.record(h.owner, m.firstEntry)
	assert.False(t, ok)
	assert.Equal(t, []int64{m.otherEntry}, h.mustFact(h.owner, m.bothSources).Sources)
	assert.Len(t, h.draftsDue(), 2, "the drafts came from other entries")
	assert.Equal(t, []int64{m.firstEntry}, h.dropper.dropped)
	assert.Equal(t, []string{knowledge.RewriteWorkName}, h.waker.woken)
	assert.Zero(t, h.purgesAsked(h.owner), "the rewrite asks for the purge, once the last copy of the entry goes")
	assert.Zero(t, h.purgesAsked(h.other))
	jobs := h.rewritesDue()
	require.Len(t, jobs, 1)
	w, err := h.rewrite(h.owner, jobs[0].ID)
	require.NoError(t, err)
	assert.Equal(t, knowledge.Rewrite{
		ID: jobs[0].ID,
		Forgotten: records.Text{
			ID: m.firstEntry, Kind: store.KindJournalEntry, Session: session,
			Fields: map[string]string{"line": "Moved the socket out of /tmp.", "why": "Asked by the user."},
		},
		Records: []int64{m.firstSummary, m.bothSources},
	}, w)
}

func TestForgettingAnEntryDeletesTheDraftsItAloneCameFromAndHoldsTheOthers(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)

	got, err := h.mem.Forget(t.Context(), h.owner, m.secondEntry)

	require.NoError(t, err)
	assert.Equal(t, []int64{m.firstSummary, m.secondSource}, got.Rewritten, "a draft is no record of the agent")
	_, err = h.draft(h.owner, m.secondDraft)
	require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
	d, err := h.draft(h.owner, m.draft)
	require.NoError(t, err)
	assert.Equal(t, []int64{m.otherEntry}, d.Sources)
	jobs := h.rewritesDue()
	require.Len(t, jobs, 1)
	w, err := h.rewrite(h.owner, jobs[0].ID)
	require.NoError(t, err)
	assert.Equal(t, []int64{m.draft}, w.Drafts)
	assert.Empty(t, h.draftsDue(), "a draft waits for the rewrite that holds it")

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, m.draft))

	assert.Empty(t, h.model.asked(), "a draft held is not merged")
	_, err = h.draft(h.owner, m.draft)
	require.NoError(t, err)
}

func TestForgetWaitsForTheMergeUnderWay(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	h.addFact(h.owner, projectFact("The recap shows the open threads."))
	forgotten := make(chan knowledge.Forgotten, 1)
	h.model.add(answer{text: `{"outcome":"new","id":""}`, before: func(context.Context) {
		go func() {
			got, err := h.mem.Forget(t.Context(), h.owner, m.secondEntry)
			assert.NoError(t, err)
			forgotten <- got
		}()
		require.Eventually(t, func() bool { return h.mem.MergesWaiting(h.owner) == 2 }, 5*time.Second, time.Millisecond)
	}})

	require.NoError(t, h.mem.Merge(t.Context(), h.owner, m.draft))

	got := <-forgotten
	merged := h.active(h.owner, records.PlaceIn(records.LevelProject, goProject))
	require.Len(t, merged, 5)
	fact := slices.Max(merged)
	assert.Contains(t, got.Rewritten, fact, "the fact of the draft merged first is rewritten")
	assert.Equal(t, []int64{m.otherEntry}, h.mustFact(h.owner, fact).Sources)
}

func TestForgettingASummaryRewritesTheEntriesOfItsSession(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)

	got, err := h.mem.Forget(t.Context(), h.owner, m.firstSummary)

	require.NoError(t, err)
	assert.Equal(t, []int64{m.firstEntry, m.secondEntry}, got.Rewritten)
}

func TestForgettingAThreadRewritesTheEntriesAndTheSummariesOfItsSession(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)

	got, err := h.mem.Forget(t.Context(), h.owner, m.thread)

	require.NoError(t, err)
	assert.Equal(t, []int64{m.firstEntry, m.secondEntry, m.firstSummary}, got.Rewritten)
}

func TestForgettingAFactRewritesItsSourcesAndTheSummariesOfTheirSessions(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)

	got, err := h.mem.Forget(t.Context(), h.owner, m.bothSources)

	require.NoError(t, err)
	assert.Equal(t, []int64{m.firstEntry, m.firstSummary, m.otherEntry, m.otherSummary}, got.Rewritten)
	_, ok := h.fact(h.owner, m.bothSources)
	assert.False(t, ok)
	assert.NotContains(t, h.documentsOf(h.owner), m.bothSources)
	replaced := h.mustFact(h.owner, m.replaced)
	assert.Equal(t, records.StateReplaced, replaced.State, "a fact a forgotten fact replaced stays replaced")
	assert.Zero(t, replaced.ReplacedBy)
	jobs := h.rewritesDue()
	require.Len(t, jobs, 1)
	w, err := h.rewrite(h.owner, jobs[0].ID)
	require.NoError(t, err)
	assert.Equal(t, records.Text{
		ID: m.bothSources, Kind: store.KindFact,
		Fields: map[string]string{"statement": "The socket lives in the data folder.", "why": "A session saw it."},
	}, w.Forgotten)
}

func TestForgettingAFactWhoseSourcesAreForgottenRewritesNothing(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	_, err := h.mem.Forget(t.Context(), h.owner, m.secondEntry)
	require.NoError(t, err)

	got, err := h.mem.Forget(t.Context(), h.owner, m.secondSource)

	require.NoError(t, err)
	assert.Equal(t, knowledge.Forgotten{ID: m.secondSource}, got)
}

func TestForgettingARecordThatCameFromNothingKeepsNoRewrite(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	lone := h.addRecord(h.owner, store.KindSessionSummary, records.SessionKey{}, map[string]string{"text": "Restored."})

	for _, id := range []int64{m.noSource, lone} {
		got, err := h.mem.Forget(t.Context(), h.owner, id)

		require.NoError(t, err)
		assert.Equal(t, knowledge.Forgotten{ID: id}, got)
	}
	assert.Empty(t, h.rewritesDue())
	assert.Empty(t, h.waker.woken, "no rewrite, nothing to wake")
	assert.Equal(t, 2, h.purgesAsked(h.owner), "with no rewrite, each forget asks for a purge")
}

func TestForgettingARecordThePersonDoesNotHoldIsNotFound(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	theirs := h.addFact(h.other, projectFact("The tests run with make test."))
	_, err := h.mem.Forget(t.Context(), h.owner, m.noSource)
	require.NoError(t, err)

	for _, id := range []int64{theirs, m.noSource, 999999} {
		_, err := h.mem.Forget(t.Context(), h.owner, id)
		require.ErrorIs(t, err, records.ErrNotFound, id)
	}
	h.mustFact(h.other, theirs)
	assert.Equal(t, []int64{m.noSource}, h.dropper.dropped)
	assert.Equal(t, 1, h.purgesAsked(h.owner), "a forget that finds nothing asks for no purge")
	assert.Zero(t, h.purgesAsked(h.other))
}

func TestForgetFailsWhenADropperFails(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	h.dropper.err = errFailure

	_, err := h.mem.Forget(t.Context(), h.owner, m.noSource)

	require.ErrorIs(t, err, errFailure)
	_, ok := h.fact(h.owner, m.noSource)
	assert.False(t, ok, "the record is forgotten all the same")
}

func TestForgettingAnIDWhoseRecordIsNotThereIsNotFound(t *testing.T) {
	h := newHarness(t)
	var id int64
	h.write(func(ctx context.Context, tx store.Tx) {
		var err error
		id, err = tx.IDs().Next(ctx, h.owner, store.KindFact)
		require.NoError(t, err)
	})

	_, err := h.mem.Forget(t.Context(), h.owner, id)

	require.ErrorIs(t, err, records.ErrNotFound)
}
