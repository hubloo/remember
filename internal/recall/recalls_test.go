package recall_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/recall"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/mocks"
)

// queries is the answer of the rewriter of the tests.
const queries = `{"queries": ["commitlint scopes", "merge commit check"]}`

// picks is the answer of the selector of the tests: two of the hits, in its own order.
const picks = `{"picks": [{"id": "1204", "takeaway": "Keep the commit small and say why."},` +
	` {"id": "91002", "takeaway": "Use the existing commitlint config, do not hand-write scopes."}]}`

// finding returns a searcher that finds found for any query of person.
func finding(t *testing.T, found ...search.Hit) *mocks.Searcher {
	t.Helper()
	searcher := mocks.NewSearcher(t)
	searcher.EXPECT().Search(mock.Anything, person, mock.Anything).Return(search.Results{Hits: found}, nil).Maybe()
	return searcher
}

func TestARecallGivesThePicksOfTheSelectorInItsOrder(t *testing.T) {
	w := newWorld(t, answering(queries), answering(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")

	w.start(t, person, m)

	assert.Equal(t, recall.Result{State: recall.StateReady, Items: []recall.Item{
		{
			ID: 1204, Kind: hits[1].Kind, CreatedAt: hits[1].CreatedAt, FirstLine: hits[1].FirstLine,
			Takeaway: "Keep the commit small and say why.",
		},
		{
			ID: 91002, Kind: hits[0].Kind, CreatedAt: hits[0].CreatedAt, FirstLine: hits[0].FirstLine,
			Takeaway: "Use the existing commitlint config, do not hand-write scopes.",
		},
	}}, w.settled(t, person, m.Key()))
}

func TestTheModelsServeARecallBeforeAnyOtherWork(t *testing.T) {
	fast, strong := answering(queries), answering(picks)
	w := newWorld(t, fast, strong, finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")

	w.start(t, person, m)
	recall.Settle(w.recalls)

	assert.Equal(t, []jobs.Priority{jobs.PriorityRecall}, fast.Priorities())
	assert.Equal(t, []jobs.Priority{jobs.PriorityRecall}, strong.Priorities())
}

func TestTheRewriterReadsTheProjectThePreviousMessageTheSessionAndTheMessage(t *testing.T) {
	fast := answering(`{"queries": []}`)
	w := newWorld(t, fast, answering(picks), mocks.NewSearcher(t))
	m := turn(9, "et le <budget> & le reste ?")
	m.SessionSoFar = []string{"one", "two", "three", "four", "five", "six", "seven"}

	w.start(t, person, m)
	recall.Settle(w.recalls)

	require.Len(t, fast.Requests(), 1)
	req := fast.Requests()[0]
	assert.Equal(t, recall.Rewriter, req.System, "the measured prompt")
	assert.Equal(t, person, req.Person, "the work of the person of the message")
	assert.JSONEq(t, string(recall.RewriterSchema), string(req.Schema))
	assert.Equal(t, model.EffortLow, req.Effort, "the effort of the recall")
	assert.Positive(t, req.Timeout, "a call that hangs never holds the recall for long")
	assert.Equal(t, map[string]any{
		"project":          "github.com/hubloo/remember",
		"previous_message": "The recap is built; shall I commit it?",
		"session_so_far":   []any{"three", "four", "five", "six", "seven"},
		"message":          "et le <budget> & le reste ?",
	}, promptOf(t, req), "the last earlier messages alone")
	assert.Contains(t, req.Prompt, "<budget> &", "the message as it was written")
	require.NoError(t, req.Validate())
}

func TestTheRewriterOfASessionOutsideAnyProjectReadsNone(t *testing.T) {
	fast := answering(`{"queries": []}`)
	w := newWorld(t, fast, answering(picks), mocks.NewSearcher(t))
	m := turn(1, "hello")
	m.Project, m.Previous, m.SessionSoFar = project.Project{}, "", nil

	w.start(t, person, m)
	recall.Settle(w.recalls)

	assert.Equal(t, map[string]any{
		"project": "", "previous_message": "", "session_so_far": []any{}, "message": "hello",
	}, promptOf(t, fast.Requests()[0]))
}

func TestTheSearchLooksInTheCurrentScopeBeforeTheMessageWithoutTheRecentSession(t *testing.T) {
	searcher := mocks.NewSearcher(t)
	m := turn(3, "pourquoi le commit est refusé ?")
	searcher.EXPECT().Search(mock.Anything, person, search.Query{
		Texts:   []string{"commitlint scopes", "merge commit check"},
		Message: "pourquoi le commit est refusé ?",
		Scope:   search.ScopeCurrent,
		Project: here,
		Before:  at,
		Session: records.SessionKey{Agent: "claude-code", ID: "s1"},
		Since:   at.Add(-3 * time.Hour),
		Limit:   8,
	}).Return(search.Results{Hits: hits}, nil).Once()
	w := newWorld(t, answering(`{"queries": [" commitlint scopes ", "", "merge commit check"]}`), answering(picks), searcher)

	w.start(t, person, m)

	assert.Equal(t, recall.StateReady, w.settled(t, person, m.Key()).State)
}

func TestTheSelectorSeesTheIdsTheDatesAndTheTextsOfTheBestCandidates(t *testing.T) {
	var many []search.Hit
	for i := range 10 {
		hit := hits[i%len(hits)]
		hit.ID = int64(100 + i)
		many = append(many, hit)
	}
	strong := answering(`{"picks": []}`)
	w := newWorld(t, answering(queries), strong, finding(t, many...))
	m := turn(3, "pourquoi le commit est refusé ?")

	w.start(t, person, m)
	recall.Settle(w.recalls)

	require.Len(t, strong.Requests(), 1)
	req := strong.Requests()[0]
	assert.Equal(t, recall.Selector, req.System, "the measured prompt")
	assert.Equal(t, person, req.Person, "the work of the person of the message")
	assert.JSONEq(t, string(recall.SelectorSchema), string(req.Schema))
	assert.Equal(t, model.EffortLow, req.Effort, "the effort of the recall")
	assert.Positive(t, req.Timeout)
	v := promptOf(t, req)
	candidates, ok := v["candidates"].([]any)
	require.True(t, ok)
	require.Len(t, candidates, 8, "the best 8 alone")
	assert.Equal(t, map[string]any{
		"id": "100", "date": "2026-12-03",
		"text": "Commitlint scopes are discovered from the folders; a merge commit failed the check.\n" +
			"A scope written by hand drifts from the folders.\ncommitlint.config.mjs",
	}, candidates[0], "the id a string, the day of the record, the text the search reads")
	assert.Equal(t, map[string]any{
		"id": "101", "date": "2026-11-20",
		"text": "Prefers small commits with a clear why.\nReviews read them one concern at a time.",
	}, candidates[1])
	delete(v, "candidates")
	assert.Equal(t, map[string]any{
		"project":          "github.com/hubloo/remember",
		"previous_message": "The recap is built; shall I commit it?",
		"session_so_far":   []any{"build the recap", "add its budget"},
		"message":          "pourquoi le commit est refusé ?",
	}, v)
}

func TestTheSelectorReadsTheFirst600CharactersOfTheTextOfACandidate(t *testing.T) {
	cases := map[string]struct{ text, read string }{
		"a shorter text, whole": {
			text: "Prefers small commits with a clear why.\nReviews read them one concern at a time.",
			read: "Prefers small commits with a clear why.\nReviews read them one concern at a time.",
		},
		"a longer text": {text: strings.Repeat("0123456789", 70), read: strings.Repeat("0123456789", 60)},
		"characters, not bytes": {
			text: strings.Repeat("é", 700),
			read: strings.Repeat("é", 600),
		},
		"a character of several bytes at the cut, whole": {
			text: strings.Repeat("a", 599) + "日本語",
			read: strings.Repeat("a", 599) + "日",
		},
		"the white space at the cut, left out": {
			text: strings.Repeat("word ", 200),
			read: strings.TrimSuffix(strings.Repeat("word ", 120), " "),
		},
		"the white space around, left out": {
			text: "\n  Prefers small commits with a clear why.\n",
			read: "Prefers small commits with a clear why.",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			hit := hits[1]
			hit.Text = c.text
			strong := answering(`{"picks": []}`)
			w := newWorld(t, answering(queries), strong, finding(t, hit))
			m := turn(3, "pourquoi le commit est refusé ?")

			w.start(t, person, m)
			recall.Settle(w.recalls)

			require.Len(t, strong.Requests(), 1)
			candidates, ok := promptOf(t, strong.Requests()[0])["candidates"].([]any)
			require.True(t, ok)
			require.Len(t, candidates, 1)
			read, ok := candidates[0].(map[string]any)["text"].(string)
			require.True(t, ok)
			assert.Equal(t, c.read, read)
			assert.True(t, utf8.ValidString(read), "never a sequence cut in two")
		})
	}
}

func TestARecallWithNothingToFindIsEmpty(t *testing.T) {
	cases := map[string]struct {
		fast, strong string
		found        []search.Hit
	}{
		"no query":             {fast: `{"queries": []}`},
		"blank queries":        {fast: `{"queries": [" ", ""]}`},
		"no candidate":         {fast: queries},
		"no pick":              {fast: queries, strong: `{"picks": []}`, found: hits},
		"ids it was not given": {fast: queries, strong: `{"picks": [{"id": "5", "takeaway": "Nothing."}]}`, found: hits},
		"no takeaway":          {fast: queries, strong: `{"picks": [{"id": "1204", "takeaway": " "}]}`, found: hits},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			strong := answering(c.strong)
			searcher := mocks.NewSearcher(t)
			if c.fast == queries {
				searcher.EXPECT().Search(mock.Anything, person, mock.Anything).Return(search.Results{Hits: c.found}, nil).Once()
			}
			w := newWorld(t, answering(c.fast), strong, searcher)
			m := turn(3, "ok go")

			w.start(t, person, m)

			assert.Equal(t, recall.Result{State: recall.StateEmpty}, w.settled(t, person, m.Key()))
			if c.strong == "" {
				assert.Empty(t, strong.Requests(), "the selector is not asked")
			}
		})
	}
}

func TestASelectorPickingACandidateTwiceGivesItOnce(t *testing.T) {
	w := newWorld(t, answering(queries), answering(`{"picks": [{"id": "1204", "takeaway": "First."},`+
		` {"id": " 1204 ", "takeaway": "Again."}, {"id": "90211", "takeaway": "Third."}]}`), finding(t, hits...))
	m := turn(3, "et le commit ?")

	w.start(t, person, m)

	result := w.settled(t, person, m.Key())
	require.Equal(t, recall.StateReady, result.State)
	require.Len(t, result.Items, 2)
	assert.Equal(t, "First.", result.Items[0].Takeaway)
	assert.Equal(t, int64(90211), result.Items[1].ID)
}

func TestAFailureFailsTheRecallAndIsLoggedWithoutWhatItHolds(t *testing.T) {
	cases := map[string]struct {
		fast, strong *fakeModel
		searchErr    error
	}{
		"the rewriter fails":                  {fast: failing(model.ErrTimeout)},
		"the rewriter answers no JSON":        {fast: answering(`commitlint scopes`)},
		"the rewriter answers another key":    {fast: answering(`{"queries": [], "why": "none"}`)},
		"the rewriter answers no queries":     {fast: answering(`{}`)},
		"the rewriter answers null":           {fast: answering(`null`)},
		"the rewriter answers four queries":   {fast: answering(`{"queries": ["a b", "c d", "e f", "g h"]}`)},
		"the rewriter answers two values":     {fast: answering(`{"queries": []} {"queries": []}`)},
		"the search fails":                    {fast: answering(queries), searchErr: errors.New("SEARCH_BROKEN")},
		"the selector fails":                  {fast: answering(queries), strong: failing(model.ErrRefused)},
		"the selector answers no picks":       {fast: answering(queries), strong: answering(`{"picks": null}`)},
		"the selector answers four picks":     {fast: answering(queries), strong: answering(`{"picks": [{"id": "1", "takeaway": "a"}, {"id": "2", "takeaway": "b"}, {"id": "3", "takeaway": "c"}, {"id": "4", "takeaway": "d"}]}`)},
		"the selector answers a pick no id":   {fast: answering(queries), strong: answering(`{"picks": [{"takeaway": "a"}]}`)},
		"the selector answers no takeaway":    {fast: answering(queries), strong: answering(`{"picks": [{"id": "1204"}]}`)},
		"the selector answers an id a number": {fast: answering(queries), strong: answering(`{"picks": [{"id": 1204, "takeaway": "a"}]}`)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if c.strong == nil {
				c.strong = answering(picks)
			}
			searcher := mocks.NewSearcher(t)
			searcher.EXPECT().Search(mock.Anything, person, mock.Anything).Return(search.Results{Hits: hits}, c.searchErr).Maybe()
			w := newWorld(t, c.fast, c.strong, searcher)
			m := turn(3, "pourquoi le commit est refusé ?")
			m.Previous = "a previous answer of the agent"

			w.start(t, person, m)

			assert.Equal(t, recall.Result{State: recall.StateFailed}, w.settled(t, person, m.Key()))
			logs := w.logs.String()
			assert.Contains(t, logs, "the recall failed")
			for _, held := range []string{"commit est refus", "previous answer", "build the recap", "commitlint", "Commitlint", "takeaway"} {
				assert.NotContains(t, logs, held)
			}
		})
	}
}

func TestStartAnswersAtOnceAndTheRecallIsPendingUntilItEnds(t *testing.T) {
	g := newGate()
	w := newWorld(t, g.model(queries), answering(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")

	w.start(t, person, m)
	g.waitEntered(t)

	assert.Equal(t, recall.Result{State: recall.StatePending}, w.get(t, person, m.Key()))
	close(g.open)
	assert.Equal(t, recall.StateReady, w.settled(t, person, m.Key()).State)
}

func TestStartingARecallAgainChangesNothing(t *testing.T) {
	fast := answering(queries)
	w := newWorld(t, fast, answering(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	first := w.settled(t, person, m.Key())

	again := m
	again.Text = "another text for the same turn"
	w.start(t, person, again)

	assert.Equal(t, first, w.settled(t, person, m.Key()))
	assert.Len(t, fast.Requests(), 1, "one recall")
}

func TestARecallGivesTheSameAnswerUntilItIsAnHourOld(t *testing.T) {
	w := newWorld(t, answering(queries), answering(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	ready := w.settled(t, person, m.Key())

	assert.Equal(t, ready, w.get(t, person, m.Key()), "asked again")
	w.clock.Advance(recall.Keep - time.Nanosecond)
	assert.Equal(t, ready, w.get(t, person, m.Key()))
	w.clock.Advance(time.Nanosecond)
	assert.Equal(t, recall.Result{State: recall.StateNotFound}, w.get(t, person, m.Key()))
	assert.Zero(t, recall.Kept(w.recalls), "forgotten")
}

func TestTheAnswerOfARecallIsACopy(t *testing.T) {
	w := newWorld(t, answering(queries), answering(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)

	w.settled(t, person, m.Key()).Items[0].Takeaway = "changed"

	assert.Equal(t, "Keep the commit small and say why.", w.get(t, person, m.Key()).Items[0].Takeaway)
}

func TestARecallStartedAgainOnceExpiredRunsAgain(t *testing.T) {
	for name, sweptBefore := range map[string]bool{"swept": false, "not swept yet": true} {
		t.Run(name, func(t *testing.T) {
			fast := answering(queries)
			w := newWorld(t, fast, answering(picks), finding(t, hits...))
			m := turn(3, "pourquoi le commit est refusé ?")
			w.start(t, person, m)
			recall.Settle(w.recalls)
			if sweptBefore {
				w.clock.Advance(recall.Keep - time.Second)
				w.start(t, person, turn(4, "a sweep a second before the recall expires"))
				recall.Settle(w.recalls)
				w.clock.Advance(time.Second)
			} else {
				w.clock.Advance(recall.Keep)
			}

			w.start(t, person, m)

			assert.Equal(t, recall.StateReady, w.settled(t, person, m.Key()).State)
			assert.Len(t, fast.Requests(), map[bool]int{false: 2, true: 3}[sweptBefore])
		})
	}
}

func TestARecallNeverStartedIsNotFound(t *testing.T) {
	w := newWorld(t, answering(queries), answering(picks), mocks.NewSearcher(t))

	assert.Equal(t, recall.Result{State: recall.StateNotFound}, w.get(t, person, recall.Key{Session: "s1", Turn: 3}))
}

func TestARecallIsReadByItsPersonAlone(t *testing.T) {
	fast := answering(queries)
	searcher := finding(t, hits...)
	searcher.EXPECT().Search(mock.Anything, another, mock.Anything).Return(search.Results{}, nil).Once()
	w := newWorld(t, fast, answering(picks), searcher)
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	recall.Settle(w.recalls)

	assert.Equal(t, recall.Result{State: recall.StateNotFound}, w.get(t, another, m.Key()))
	w.start(t, another, m)
	assert.Equal(t, recall.Result{State: recall.StateEmpty}, w.settled(t, another, m.Key()), "a recall of its own")
	assert.Equal(t, recall.StateReady, w.get(t, person, m.Key()).State)
	assert.Len(t, fast.Requests(), 2)
}

func TestAnInvalidMessageStartsNothing(t *testing.T) {
	fast := answering(queries)
	w := newWorld(t, fast, answering(picks), mocks.NewSearcher(t))
	m := turn(3, " ")

	err := w.recalls.Start(t.Context(), person, m)

	require.ErrorIs(t, err, recall.ErrInvalidRecall)
	assert.Equal(t, recall.StateNotFound, w.get(t, person, m.Key()).State)
	assert.Zero(t, recall.Kept(w.recalls))
}

func TestAForgottenRecordLeavesTheRecallsReady(t *testing.T) {
	w := newWorld(t, answering(queries), answering(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	recall.Settle(w.recalls)

	require.NoError(t, w.recalls.Drop(t.Context(), person, 1204))

	result := w.get(t, person, m.Key())
	require.Len(t, result.Items, 1)
	assert.Equal(t, int64(91002), result.Items[0].ID)
	require.NoError(t, w.recalls.Drop(t.Context(), person, 91002))
	assert.Equal(t, recall.Result{State: recall.StateEmpty}, w.get(t, person, m.Key()), "no item left")
	require.NoError(t, w.recalls.Drop(t.Context(), person, 91002))
	assert.Equal(t, recall.Result{State: recall.StateEmpty}, w.get(t, person, m.Key()))
}

func TestARecordForgottenWhileTheRecallIsAtWorkLeavesItsItems(t *testing.T) {
	g := newGate()
	w := newWorld(t, answering(queries), g.model(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	g.waitEntered(t)

	require.NoError(t, w.recalls.Drop(t.Context(), person, 1204))
	close(g.open)

	result := w.settled(t, person, m.Key())
	require.Len(t, result.Items, 1)
	assert.Equal(t, int64(91002), result.Items[0].ID)
}

func TestARecordForgottenBeforeTheSelectionNeverReachesTheSelector(t *testing.T) {
	g := newGate()
	strong := answering(`{"picks": [{"id": "90211", "takeaway": "Pair behind the VPN with care."}]}`)
	w := newWorld(t, g.model(queries), strong, finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	g.waitEntered(t)

	require.NoError(t, w.recalls.Drop(t.Context(), person, 1204))
	close(g.open)

	assert.Equal(t, recall.StateReady, w.settled(t, person, m.Key()).State)
	require.Len(t, strong.Requests(), 1)
	candidates, ok := promptOf(t, strong.Requests()[0])["candidates"].([]any)
	require.True(t, ok)
	var ids []any
	for _, c := range candidates {
		ids = append(ids, c.(map[string]any)["id"])
	}
	assert.Equal(t, []any{"91002", "90211"}, ids)
}

func TestARecordForgottenByAnotherPersonLeavesTheRecallAlone(t *testing.T) {
	w := newWorld(t, answering(queries), answering(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	ready := w.settled(t, person, m.Key())

	require.NoError(t, w.recalls.Drop(t.Context(), another, 1204))

	assert.Equal(t, ready, w.get(t, person, m.Key()))
}

func TestAPersonKeepsAHundredRecallsTheOldestPushedOut(t *testing.T) {
	g := newGate()
	searcher := finding(t, hits...)
	searcher.EXPECT().Search(mock.Anything, another, mock.Anything).Return(search.Results{}, nil).Once()
	w := newWorld(t, answering(queries), g.model(picks), searcher)
	w.start(t, another, turn(1, "someone else"))
	for n := 1; n <= recall.PerPerson; n++ {
		w.start(t, person, turn(n, fmt.Sprintf("message %d", n)))
	}
	for range recall.PerPerson {
		g.waitEntered(t)
	}

	w.start(t, person, turn(recall.PerPerson+1, "one more"))

	require.ErrorIs(t, g.waitEnded(t), context.Canceled, "the work of the oldest stops")
	assert.Equal(t, recall.StateNotFound, w.get(t, person, turn(1, "").Key()).State)
	assert.Equal(t, recall.StatePending, w.get(t, person, turn(2, "").Key()).State)
	assert.Equal(t, recall.PerPerson+1, recall.Kept(w.recalls), "a hundred, and the one of the other person")
	close(g.open)
	assert.Equal(t, recall.StateReady, w.settled(t, person, turn(recall.PerPerson+1, "").Key()).State)
	assert.Equal(t, recall.StateEmpty, w.get(t, another, turn(1, "").Key()).State, "untouched")
}

func TestTheRecallsAnHourOldAreSweptAwayAMinuteApart(t *testing.T) {
	g := newGate()
	searcher := finding(t, hits...)
	searcher.EXPECT().Search(mock.Anything, another, mock.Anything).Return(search.Results{}, nil).Once()
	w := newWorld(t, answering(queries), g.model(picks), searcher)
	w.start(t, another, turn(1, "someone else"))
	startAt := func(n int, after time.Duration) {
		w.clock.Advance(after)
		w.start(t, person, turn(n, fmt.Sprintf("message %d", n)))
		g.waitEntered(t)
	}
	startAt(1, 0)
	startAt(2, 30*time.Second)
	require.Equal(t, 3, recall.Kept(w.recalls))

	startAt(3, recall.Keep-30*time.Second)

	require.ErrorIs(t, g.waitEnded(t), context.Canceled, "the work of a recall swept stops")
	assert.Equal(t, 2, recall.Kept(w.recalls), "the recalls an hour old swept, whoever they are of")
	startAt(4, 30*time.Second)
	assert.Equal(t, 3, recall.Kept(w.recalls), "the second, an hour old, waits for the next sweep")
	startAt(5, recall.SweepEvery-30*time.Second)
	require.ErrorIs(t, g.waitEnded(t), context.Canceled)
	assert.Equal(t, 3, recall.Kept(w.recalls))
	close(g.open)
	for n := 3; n <= 5; n++ {
		assert.Equal(t, recall.StateReady, w.settled(t, person, turn(n, "").Key()).State, n)
	}
}

func TestStoppingTheServerStopsTheRecallsAtWork(t *testing.T) {
	g := newGate()
	w := newWorld(t, answering(queries), g.model(picks), finding(t, hits...))
	m := turn(3, "pourquoi le commit est refusé ?")
	w.start(t, person, m)
	g.waitEntered(t)

	w.lifecycle.RequireStop()

	require.ErrorIs(t, g.waitEnded(t), context.Canceled)
	assert.NotContains(t, w.logs.String(), "the recall failed", "no fault of the recall")
	w.start(t, person, turn(4, "after the stop"))
	assert.Equal(t, recall.StateNotFound, w.get(t, person, turn(4, "").Key()).State, "nothing starts")
}

func TestStoppingGivesUpOnARecallThatDoesNotStop(t *testing.T) {
	entered, canceled, open := make(chan struct{}), make(chan struct{}), make(chan struct{})
	stubborn := &fakeModel{answer: func(ctx context.Context, _ model.Request) (model.Response, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-open
		return model.Response{}, ctx.Err()
	}}
	w := newWorld(t, stubborn, answering(picks), mocks.NewSearcher(t))
	w.start(t, person, turn(3, "pourquoi le commit est refusé ?"))
	<-entered
	stop, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- w.lifecycle.Stop(stop) }()
	select {
	case <-canceled:
	case <-time.After(bound):
		require.FailNow(t, "the recall was not stopped")
	}

	cancel()

	require.ErrorIs(t, <-stopped, context.Canceled)
	close(open)
	recall.Settle(w.recalls)
}

func TestTheRecallsNeedAModelForEachRole(t *testing.T) {
	for name, models := range map[string]registry{
		"no fast model":   {model.Strong: answering(picks)},
		"no strong model": {model.Fast: answering(queries)},
	} {
		_, err := recall.NewWithClock(fxtest.NewLifecycle(t), models, mocks.NewSearcher(t), zerolog.Nop(), time.Now)

		assert.ErrorIs(t, err, model.ErrUnknownRole, name)
	}
}
