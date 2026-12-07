package knowledge_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/jobs/jobstest"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/knowledge/mocks"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func TestTheMergeWorkPassesTheContractOfAWork(t *testing.T) {
	jobstest.RunWork(t, func(t *testing.T) jobstest.Subject {
		h := newHarness(t)
		return jobstest.Subject{
			Work: knowledge.NewMergeWork(h.store, h.drafts, h.mem),
			Queue: func(t *testing.T) string {
				t.Helper()
				id := h.addDraft(h.owner, draftOf("The tests run with make test.", records.OriginObserved))
				return records.Job{Person: h.owner, ID: id}.Key()
			},
			Ledger: jobssqlite.NewLedger(h.db),
		}
	})
}

func TestTheRewriteWorkPassesTheContractOfAWork(t *testing.T) {
	jobstest.RunWork(t, func(t *testing.T) jobstest.Subject {
		h := newHarness(t)
		return jobstest.Subject{
			Work: knowledge.NewRewriteWork(h.store, h.rewrites, h.mem),
			Queue: func(t *testing.T) string {
				t.Helper()
				// The records of the rewrite are forgotten already: a run deletes it, and asks nothing.
				var id int64
				h.write(func(ctx context.Context, tx store.Tx) {
					var err error
					id, err = h.rewrites(tx).Add(ctx, h.owner, knowledge.Rewrite{
						Forgotten: records.Text{ID: 1, Kind: store.KindFact, Fields: map[string]string{"statement": "A fact."}},
						Records:   []int64{999999},
					})
					require.NoError(t, err)
				})
				return records.Job{Person: h.owner, ID: id}.Key()
			},
			Ledger: jobssqlite.NewLedger(h.db),
		}
	})
}

func TestTheWorksAreNamedAfterTheKnowledge(t *testing.T) {
	h := newHarness(t)

	assert.Equal(t, knowledge.MergeWorkName, knowledge.NewMergeWork(h.store, h.drafts, h.mem).Name())
	assert.Equal(t, knowledge.RewriteWorkName, knowledge.NewRewriteWork(h.store, h.rewrites, h.mem).Name())
}

func TestTheRewriteWorkRewritesTheRecordsOfAForgottenOne(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	h.model.answer(map[string]any{"records": []map[string]string{
		{"id": id(m.firstSummary), "text": "Worked on the server."},
		{"id": id(m.bothSources), "statement": "The socket lives in a folder.", "why": ""},
	}})
	w := knowledge.NewRewriteWork(h.store, h.rewrites, h.mem)

	keys, err := w.Due(t.Context(), 10)

	require.NoError(t, err)
	assert.Equal(t, []string{records.Job{Person: h.owner, ID: row}.Key()}, keys)
	require.NoError(t, w.Run(t.Context(), keys[0]))
	assert.Equal(t, "The socket lives in a folder.", h.mustFact(h.owner, m.bothSources).Statement)
}

func TestAWorkWaitsForAModelThatCannotBeReached(t *testing.T) {
	h := newHarness(t)
	h.addFact(h.owner, projectFact("The tests run with make test."))
	row := h.addDraft(h.owner, draftOf("The tests run with colony test.", records.OriginObserved))
	h.model.add(answer{err: model.ErrUnavailable})
	w := knowledge.NewMergeWork(h.store, h.drafts, h.mem)

	err := w.Run(t.Context(), records.Job{Person: h.owner, ID: row}.Key())

	require.ErrorIs(t, err, jobs.ErrLater)
	require.ErrorIs(t, err, model.ErrUnavailable)
}

func TestAWorkHoldsTheWorkOfAPersonWhoseCredentialsDoNotWork(t *testing.T) {
	h := newHarness(t)
	h.addFact(h.owner, projectFact("The tests run with make test."))
	row := h.addDraft(h.owner, draftOf("The tests run with colony test.", records.OriginObserved))
	h.model.add(answer{err: model.ErrCredentialsUnavailable})
	w := knowledge.NewMergeWork(h.store, h.drafts, h.mem)

	err := w.Run(t.Context(), records.Job{Person: h.owner, ID: row}.Key())

	require.ErrorIs(t, err, jobs.ErrHeld)
	person, _ := jobs.HeldPerson(err)
	assert.Equal(t, h.owner, person, "a release of the person runs it again")
	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.NotErrorIs(t, err, jobs.ErrLater, "the work of the others goes on")
}

// withPriority matches a context that carries p.
func withPriority(p jobs.Priority) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return jobs.PriorityOf(ctx) == p })
}

func TestTheWorksRunWithTheirPriority(t *testing.T) {
	h := newHarness(t)
	merger, rewriter := mocks.NewMerger(t), mocks.NewRewriter(t)
	merger.EXPECT().Merge(withPriority(jobs.PrioritySessionEnd), int64(3), int64(4)).Return(nil)
	rewriter.EXPECT().Rewrite(withPriority(jobs.PriorityRest), int64(3), int64(4)).Return(nil)
	ctx := jobs.WithPriority(t.Context(), jobs.PriorityRecall)

	require.NoError(t, knowledge.NewMergeWork(h.store, h.drafts, merger).Run(ctx, "3/4"))
	require.NoError(t, knowledge.NewRewriteWork(h.store, h.rewrites, rewriter).Run(ctx, "3/4"))
}

func TestTheWorksFailWithWhatTheyRun(t *testing.T) {
	h := newHarness(t)
	merger, rewriter := mocks.NewMerger(t), mocks.NewRewriter(t)
	merger.EXPECT().Merge(mock.Anything, int64(3), int64(4)).Return(errFailure)
	rewriter.EXPECT().Rewrite(mock.Anything, int64(3), int64(4)).Return(errFailure)
	merges := knowledge.NewMergeWork(h.store, h.drafts, merger)
	rewrites := knowledge.NewRewriteWork(h.store, h.rewrites, rewriter)

	require.ErrorIs(t, merges.Run(t.Context(), "3/4"), errFailure)
	require.ErrorIs(t, rewrites.Run(t.Context(), "3/4"), errFailure)
	require.ErrorIs(t, merges.Run(t.Context(), "3"), records.ErrInvalidJob)
	require.ErrorIs(t, rewrites.Run(t.Context(), "/4"), records.ErrInvalidJob)
	_, err := h.db.ExecContext(t.Context(), "DROP TABLE drafts")
	require.NoError(t, err)
	_, err = merges.Due(t.Context(), 1)
	require.Error(t, err)
}
