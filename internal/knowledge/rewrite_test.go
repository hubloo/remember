package knowledge_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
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
	_, err := h.rewrite(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrRewriteNotFound)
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
			_, err = h.rewrite(h.owner, row)
			require.NoError(t, err)
			fields, rewrites, _ := h.record(h.owner, m.firstSummary)
			assert.Equal(t, "Moved the socket.", fields["text"])
			assert.Zero(t, rewrites)
			assert.Equal(t, "The socket lives in the data folder.", h.mustFact(h.owner, m.bothSources).Statement)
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
