package knowledge_test

import (
	"context"
	"errors"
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

// forgetFirstEntry forgets the first entry of m, and returns the row of its rewrite: the summary of
// its session and the fact it is a source of are to rewrite.
func forgetFirstEntry(t *testing.T, h *harness, m memoryOfTwoSessions) int64 {
	t.Helper()
	_, err := h.mem.Forget(t.Context(), h.owner, m.firstEntry)
	require.NoError(t, err)
	jobs := h.rewritesDue()
	require.Len(t, jobs, 1)
	return jobs[0].ID
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

// forgetSecondEntry forgets the second entry of m, and returns the row of its rewrite: the summary of
// its session and the fact it is a source of are to rewrite, and the draft of m, which it holds.
func forgetSecondEntry(t *testing.T, h *harness, m memoryOfTwoSessions) int64 {
	t.Helper()
	_, err := h.mem.Forget(t.Context(), h.owner, m.secondEntry)
	require.NoError(t, err)
	jobs := h.rewritesDue()
	require.Len(t, jobs, 1)
	return jobs[0].ID
}

// misses returns the misses of the rewrite row of the owner.
func misses(t *testing.T, h *harness, row int64) int {
	t.Helper()
	w, err := h.rewrite(h.owner, row)
	require.NoError(t, err)
	return w.Misses
}

func TestARewriteTakesTheForgottenRecordOutOfTheRecordsItCameFrom(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	h.model.answer(map[string]any{"records": []map[string]string{
		{"id": id(m.firstSummary), "text": "Worked on the server."},
		{"id": id(m.bothSources), "statement": "The socket lives in a folder of the server.", "why": "A session saw it."},
	}})

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	asked := h.model.asked()
	require.Len(t, asked, 1)
	assert.Equal(t, knowledge.RewritingSystem, asked[0].System)
	assert.Equal(t, h.owner, asked[0].Person, "the work of the person who forgot")
	assert.NotEmpty(t, asked[0].Schema)
	assert.Equal(t, map[string]any{
		"forgotten": map[string]any{"kind": "journal entry", "line": "Moved the socket out of /tmp.", "why": "Asked by the user."},
		"records": []any{
			map[string]any{"id": id(m.firstSummary), "kind": "session summary", "text": "Moved the socket."},
			map[string]any{
				"id": id(m.bothSources), "kind": "fact", "statement": "The socket lives in the data folder.",
				"why": "A session saw it.",
			},
		},
	}, input(t, asked[0]))
	fields, rewrites, ok := h.record(h.owner, m.firstSummary)
	require.True(t, ok)
	assert.Equal(t, map[string]string{"text": "Worked on the server."}, fields)
	assert.Equal(t, 1, rewrites)
	f := h.mustFact(h.owner, m.bothSources)
	assert.Equal(t, "The socket lives in a folder of the server.", f.Statement)
	assert.Equal(t, "A session saw it.", f.Why)
	doc := h.documentsOf(h.owner)[m.bothSources]
	assert.Equal(t, "The socket lives in a folder of the server.\nA session saw it.", doc.Text)
	assert.Equal(t, "The socket lives in a folder of the server.", doc.FirstLine)
	assert.Equal(t, 2, doc.Puts)
	assert.Equal(t, 1, h.purgesAsked(h.owner), "the end of the rewrite asked for the purge, the forget did not")
	_, err := h.rewrite(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrRewriteNotFound, "the text of the forgotten record goes with its rewrite")
}

func TestARewriteRewritesTheDraftsItHoldsAndLetsThemGo(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetSecondEntry(t, h, m)
	h.model.answer(map[string]any{"records": []map[string]string{
		{"id": id(m.firstSummary), "text": "Moved the socket."},
		{"id": id(m.secondSource), "statement": "The recap is built.", "why": "A session saw it."},
		{"id": "#draft-" + id(m.draft), "statement": "The recap lists the threads.", "why": "A session met it."},
		{"id": id(m.draft), "statement": "Not given.", "why": ""},
	}})

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	given, _ := input(t, h.model.asked()[0])["records"].([]any)
	require.Len(t, given, 3)
	assert.Equal(t, map[string]any{
		"id": "draft-" + id(m.draft), "kind": "fact", "statement": "The recap lists the open threads.",
		"why": "A session met it.",
	}, given[2])
	d, err := h.draft(h.owner, m.draft)
	require.NoError(t, err)
	assert.Equal(t, "The recap lists the threads.", d.Statement)
	assert.Equal(t, []int64{m.otherEntry}, d.Sources)
	assert.Equal(t, []records.Job{{Person: h.owner, ID: m.draft}}, h.draftsDue(), "the draft goes back to its merge")
	assert.Equal(t, []string{knowledge.RewriteWorkName, knowledge.MergeWorkName}, h.waker.woken)
	assert.Equal(t, "The recap is built.", h.mustFact(h.owner, m.secondSource).Statement)
}

func TestARewriteLeavesOutTheDraftsDeletedSince(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetSecondEntry(t, h, m)
	_, err := h.mem.Forget(t.Context(), h.owner, m.otherEntry)
	require.NoError(t, err)
	h.model.answer(map[string]any{"records": []map[string]string{
		{"id": id(m.firstSummary), "text": "Worked."},
		{"id": id(m.secondSource), "statement": "The recap is built.", "why": ""},
	}})

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	given, _ := input(t, h.model.asked()[0])["records"].([]any)
	assert.Len(t, given, 2, "the draft went with its last source")
}

func TestARewriteTheModelMissesForTheLastTimeEmptiesWhatItLeftOut(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	h.write(func(ctx context.Context, tx store.Tx) {
		require.NoError(t, h.documents(tx).Put(ctx, h.owner, search.Document{
			ID: m.firstSummary, Kind: store.KindSessionSummary, Text: "Moved the socket.",
		}))
	})
	for range knowledge.RewriteMisses {
		h.model.answer(map[string]any{"records": []map[string]string{
			{"id": id(m.firstSummary), "text": "Worked on the server."},
			{"id": id(m.bothSources), "statement": "A socket in a folder."},
		}})
	}

	for miss := 1; miss < knowledge.RewriteMisses; miss++ {
		require.ErrorIs(t, h.mem.Rewrite(t.Context(), h.owner, row), model.ErrFailed)
		assert.Equal(t, miss, misses(t, h, row))
		assert.Equal(t, "The socket lives in the data folder.", h.mustFact(h.owner, m.bothSources).Statement)
	}
	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	fields, _, _ := h.record(h.owner, m.firstSummary)
	assert.Equal(t, map[string]string{"text": "Worked on the server."}, fields, "what the answer rewrote whole is written")
	f := h.mustFact(h.owner, m.bothSources)
	assert.Empty(t, f.Statement)
	assert.Empty(t, f.Why)
	assert.Equal(t, []int64{m.otherEntry}, f.Sources, "it keeps its id and the rest")
	assert.NotContains(t, h.documentsOf(h.owner), m.bothSources)
	_, err := h.rewrite(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrRewriteNotFound, "the forgotten text goes")
	logs := h.logs.String()
	assert.Contains(t, logs, `"records":[`+id(m.bothSources)+`]`)
	assert.Contains(t, logs, `"rewrite":`+id(row))
	for _, text := range []string{"socket", "Socket", "server", "tmp"} {
		assert.NotContains(t, logs, text)
	}
}

func TestARewriteTheModelFailsForTheLastTimeEmptiesEveryRecordAndDeletesItsDrafts(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetSecondEntry(t, h, m)
	h.write(func(ctx context.Context, tx store.Tx) {
		require.NoError(t, h.documents(tx).Put(ctx, h.owner, search.Document{
			ID: m.firstSummary, Kind: store.KindSessionSummary, Text: "Moved the socket.",
		}))
	})
	h.model.add(answer{err: model.ErrRefused})
	h.model.add(answer{text: "Worked."})
	h.model.add(answer{err: model.ErrTimeout})

	for range knowledge.RewriteMisses - 1 {
		require.Error(t, h.mem.Rewrite(t.Context(), h.owner, row))
	}
	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	fields, _, ok := h.record(h.owner, m.firstSummary)
	require.True(t, ok)
	assert.Equal(t, map[string]string{"text": ""}, fields)
	assert.NotContains(t, h.documentsOf(h.owner), m.firstSummary)
	assert.Empty(t, h.mustFact(h.owner, m.secondSource).Statement)
	_, err := h.draft(h.owner, m.draft)
	require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
	assert.Contains(t, h.logs.String(), `"drafts":[`+id(m.draft)+`]`)
	assert.Equal(t, 1, h.purgesAsked(h.owner), "the end of the rewrite that emptied asked for the purge")
	_, err = h.rewrite(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrRewriteNotFound)
}

func TestARewriteCountsNoMissForAnOutageNorTheEndOfItsRun(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	ended, cancel := context.WithCancel(t.Context())
	outages := []error{model.ErrUnavailable, model.ErrCredentialsUnavailable}
	for i := range knowledge.RewriteMisses {
		h.model.add(answer{err: outages[i%len(outages)]})
	}
	h.model.add(answer{err: model.ErrTimeout, before: func(context.Context) { cancel() }})

	for i := range knowledge.RewriteMisses {
		require.ErrorIs(t, h.mem.Rewrite(t.Context(), h.owner, row), outages[i%len(outages)])
	}
	require.Error(t, h.mem.Rewrite(ended, h.owner, row))

	assert.Zero(t, misses(t, h, row))
	assert.Equal(t, "The socket lives in the data folder.", h.mustFact(h.owner, m.bothSources).Statement)
}

func TestARewriteFailsWhenItCannotCountAMiss(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	h.model.add(answer{text: "Worked.", before: func(context.Context) {
		h.write(func(ctx context.Context, tx store.Tx) {
			require.NoError(t, h.rewrites(tx).Delete(ctx, h.owner, row))
		})
	}})

	err := h.mem.Rewrite(t.Context(), h.owner, row)

	require.ErrorIs(t, err, model.ErrFailed)
	require.ErrorIs(t, err, knowledge.ErrRewriteNotFound)
}

func TestARewriteLeavesARecordItDoesNotChangeAsItWas(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	h.model.answer(map[string]any{"records": []map[string]string{
		{"id": id(m.firstSummary), "text": "Moved the socket."},
		{"id": id(m.bothSources), "statement": "The socket lives in the data folder.", "why": "A session saw it."},
		{"id": id(m.secondEntry), "line": "Not given.", "why": ""},
	}})

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	_, rewrites, _ := h.record(h.owner, m.firstSummary)
	assert.Zero(t, rewrites)
	assert.Equal(t, 1, h.documentsOf(h.owner)[m.bothSources].Puts, "its vector is kept")
	fields, rewrites, _ := h.record(h.owner, m.secondEntry)
	assert.Equal(t, "Added the recap.", fields["line"], "an id the prompt did not give is ignored")
	assert.Zero(t, rewrites)
	assert.Empty(t, h.rewritesDue())
}

func TestARewriteLeavesOutTheRecordsForgottenSince(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	_, err := h.mem.Forget(t.Context(), h.owner, m.firstSummary)
	require.NoError(t, err)
	h.model.answer(map[string]any{"records": []map[string]string{
		{"id": id(m.bothSources), "statement": "The socket lives in a folder of the server.", "why": ""},
	}})

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	records, _ := input(t, h.model.asked()[0])["records"].([]any)
	require.Len(t, records, 1)
	assert.Equal(t, id(m.bothSources), records[0].(map[string]any)["id"])
	assert.Empty(t, h.mustFact(h.owner, m.bothSources).Why)
}

func TestARewriteWhoseRecordsAreAllForgottenAsksNothing(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	for _, forgotten := range []int64{m.firstSummary, m.bothSources} {
		_, err := h.mem.Forget(t.Context(), h.owner, forgotten)
		require.NoError(t, err)
	}

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	assert.Empty(t, h.model.asked())
	assert.Equal(t, 1, h.purgesAsked(h.owner), "a rewrite with nothing left asks for the purge as it ends")
	_, err := h.rewrite(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrRewriteNotFound)
}

func TestARewriteOfDraftsAloneAsksForAPurgeAsItEnds(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetSecondEntry(t, h, m)
	for _, forgotten := range []int64{m.firstSummary, m.secondSource} {
		_, err := h.mem.Forget(t.Context(), h.owner, forgotten)
		require.NoError(t, err)
	}
	asked := h.purgesAsked(h.owner)
	h.model.answer(map[string]any{"records": []map[string]string{
		{"id": "draft-" + id(m.draft), "statement": "The recap lists the threads.", "why": "A session met it."},
	}})

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	d, err := h.draft(h.owner, m.draft)
	require.NoError(t, err)
	assert.Equal(t, "The recap lists the threads.", d.Statement)
	assert.Equal(t, asked+1, h.purgesAsked(h.owner), "the document of the forgotten entry left the index with the forget")
}

func TestARewriteSkipsARecordForgottenWhileTheModelWorks(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	h.model.add(answer{
		text: `{"records":[{"id":"` + id(m.firstSummary) + `","text":"Worked."},` +
			`{"id":"` + id(m.bothSources) + `","statement":"A socket.","why":""}]}`,
		before: func(ctx context.Context) {
			_, err := h.mem.Forget(ctx, h.owner, m.firstSummary)
			require.NoError(t, err)
		},
	})

	require.NoError(t, h.mem.Rewrite(t.Context(), h.owner, row))

	assert.Equal(t, "A socket.", h.mustFact(h.owner, m.bothSources).Statement)
	_, _, ok := h.record(h.owner, m.firstSummary)
	assert.False(t, ok)
	_, err := h.rewrite(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrRewriteNotFound)
}

func TestARewriteThatFailsKeepsTheForgottenTextAndChangesNothing(t *testing.T) {
	cases := map[string]func(m memoryOfTwoSessions) answer{
		"a record left out": func(m memoryOfTwoSessions) answer {
			return answer{text: `{"records":[{"id":"` + id(m.firstSummary) + `","text":"Worked."}]}`}
		},
		"a field left out": func(m memoryOfTwoSessions) answer {
			return answer{text: `{"records":[{"id":"` + id(m.firstSummary) + `","text":"Worked."},` +
				`{"id":"` + id(m.bothSources) + `","statement":"A socket."}]}`}
		},
		"not json":                    func(memoryOfTwoSessions) answer { return answer{text: "Worked."} },
		"the model cannot be reached": func(memoryOfTwoSessions) answer { return answer{err: model.ErrUnavailable} },
	}
	for name, a := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			m := twoSessions(h)
			row := forgetFirstEntry(t, h, m)
			h.model.add(a(m))

			err := h.mem.Rewrite(t.Context(), h.owner, row)

			require.Error(t, err)
			assert.NotContains(t, err.Error(), "Worked")
			w, err := h.rewrite(h.owner, row)
			require.NoError(t, err)
			if errors.Is(a(m).err, model.ErrUnavailable) {
				assert.Zero(t, w.Misses, "an outage is no fault of the model")
			} else {
				assert.Equal(t, 1, w.Misses)
			}
			fields, rewrites, _ := h.record(h.owner, m.firstSummary)
			assert.Equal(t, "Moved the socket.", fields["text"])
			assert.Zero(t, rewrites)
			assert.Equal(t, "The socket lives in the data folder.", h.mustFact(h.owner, m.bothSources).Statement)
			assert.Zero(t, h.purgesAsked(h.owner), "the forgotten text is still there: no purge yet")
		})
	}
}

func TestARewriteDoneAlreadyIsNotFound(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)

	require.ErrorIs(t, h.mem.Rewrite(t.Context(), h.other, row), knowledge.ErrRewriteNotFound)
	require.ErrorIs(t, h.mem.Rewrite(t.Context(), h.owner, row+1), knowledge.ErrRewriteNotFound)
	assert.Empty(t, h.model.asked())
}

func TestARewriteGivesUpWhenItsCtxEndsWhileItWaitsForItsTurn(t *testing.T) {
	h := newHarness(t)
	m := twoSessions(h)
	row := forgetFirstEntry(t, h, m)
	rewriting, release := make(chan struct{}), make(chan struct{})
	h.model.add(answer{
		text: `{"records":[{"id":"` + id(m.firstSummary) + `","text":"Worked."},` +
			`{"id":"` + id(m.bothSources) + `","statement":"A socket.","why":""}]}`,
		before: func(context.Context) {
			close(rewriting)
			<-release
		},
	})
	done := make(chan error, 1)
	go func() { done <- h.mem.Rewrite(t.Context(), h.owner, row) }()
	<-rewriting

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, h.mem.Rewrite(ended, h.owner, row), context.Canceled)
	close(release)

	require.NoError(t, <-done)
}
