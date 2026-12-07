package session_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	jobsmocks "github.com/hubloo/remember/internal/jobs/mocks"
	"github.com/hubloo/remember/internal/journal"
	journalmocks "github.com/hubloo/remember/internal/journal/mocks"
	"github.com/hubloo/remember/internal/knowledge"
	knowledgemocks "github.com/hubloo/remember/internal/knowledge/mocks"
	"github.com/hubloo/remember/internal/model"
	modelmocks "github.com/hubloo/remember/internal/model/mocks"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	searchmocks "github.com/hubloo/remember/internal/search/mocks"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/session/mocks"
	"github.com/hubloo/remember/internal/store"
)

// now is the time of the clock of the ender in the tests.
var now = last.Add(time.Minute)

// due is a session whose end is due: asked for its 4 turns, the first 2 ended already.
var due = session.Session{
	ID: 5, Key: key, Machine: 7, Project: goProject, First: last.Add(-time.Hour), Last: last,
	TurnsReceived: 4, TurnsEnded: 2, EndAsked: 4,
}

var (
	parsed = journal.Entry{
		ID: 101, Session: key, Turn: 3, Machine: 7, Project: goProject, Genre: records.GenreChange,
		Line: "Moved the parser to internal/parse.", Why: "To test it alone.", Files: []string{"internal/parse/parse.go"},
		CreatedAt: last,
	}
	decided = journal.Entry{
		ID: 102, Session: key, Turn: 4, Machine: 7, Project: goProject,
		Genre: records.GenreDecision, Line: "Kept one commit per concern.", Why: "The user asked for it.", CreatedAt: last,
	}
	pairing = session.Thread{
		ID: 201, Session: records.SessionKey{Agent: "claude-code", ID: "z0"}, Machine: 8,
		Project: goProject, Subject: "Pairing", Text: "The join step fails behind the proxy.", CreatedAt: last.Add(-time.Hour),
	}
	benchmarks = session.Thread{
		ID: 202, Session: records.SessionKey{Agent: "claude-code", ID: "z0"}, Machine: 8,
		Project: goProject, Subject: "Benchmarks", Text: "Run the benchmarks of the lexer.", CreatedAt: last.Add(-time.Hour),
	}
)

// answer is an answer of the model to the end of due.
const answer = `{"summary": "Moved the parser to its own package. Kept one commit per concern.",
 "threads_closed": ["201", "999"],
 "threads_left": [{"subject": "Parser benchmarks", "text": "The benchmarks of the parser are not run yet."}],
 "facts": [
  {"statement": "The parser of the project lives in internal/parse.", "level": "project", "nature": "pointer",
   "origin": "observed", "why": "The session moved it there.", "sources": ["101", "555"]},
  {"statement": "The user wants one commit per concern.", "level": "user", "nature": "preference",
   "origin": "said-by-user", "why": "The user asked for it.", "sources": ["102"]},
  {"statement": " ", "level": "user", "nature": "rule", "origin": "inferred", "why": "", "sources": []}
 ]}`

// units runs each unit of work at once, with a ctx marked as one, without a transaction.
type units struct{}

func (units) WithTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return fn(store.ContextInTx(ctx), nil)
}

func (units) Read(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return fn(store.ContextInTx(ctx), nil)
}

// harness is an Ender on mocks.
type harness struct {
	sessions  *mocks.Sessions
	summaries *mocks.Summaries
	threads   *mocks.Threads
	traces    *journalmocks.Traces
	entries   *journalmocks.Entries
	drafts    *knowledgemocks.Drafts
	documents *searchmocks.Documents
	registry  *modelmocks.Registry
	strong    *modelmocks.Model
	waker     *jobsmocks.Waker
	ender     session.Ender
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		sessions: mocks.NewSessions(t), summaries: mocks.NewSummaries(t), threads: mocks.NewThreads(t),
		traces: journalmocks.NewTraces(t), entries: journalmocks.NewEntries(t), drafts: knowledgemocks.NewDrafts(t),
		documents: searchmocks.NewDocuments(t), registry: modelmocks.NewRegistry(t), strong: modelmocks.NewModel(t),
		waker: jobsmocks.NewWaker(t),
	}
	h.ender = session.NewEnderAt(session.EnderParams{
		Store:     units{},
		Sessions:  func(store.Tx) session.Sessions { return h.sessions },
		Summaries: func(store.Tx) session.Summaries { return h.summaries },
		Threads:   func(store.Tx) session.Threads { return h.threads },
		Traces:    func(store.Tx) journal.Traces { return h.traces },
		Entries:   func(store.Tx) journal.Entries { return h.entries },
		Drafts:    func(store.Tx) knowledge.Drafts { return h.drafts },
		Documents: func(store.Tx) search.Documents { return h.documents },
		Models:    h.registry,
		Waker:     h.waker,
	}, func() time.Time { return now })
	return h
}

// covers has the session s read, due, with no trace pending, and the entries of the turns its end
// covers, as many times as the end reads them.
func (h *harness) covers(s session.Session, entries []journal.Entry, times int) {
	h.sessions.EXPECT().Get(mock.Anything, ada, s.ID).Return(s, nil).Times(times)
	h.traces.EXPECT().Pending(mock.Anything, ada, s.Key).Return(0, nil).Once()
	h.entries.EXPECT().OfTurns(mock.Anything, ada, s.Key, s.TurnsEnded, s.EndCovers()).Return(entries, nil).Times(times)
}

// earlier is the latest summary of due.
var earlier = session.Summary{ID: 90, Session: key, Text: "Earlier."}

// context has the end read the earlier summary of due and the open threads of its project.
func (h *harness) context() {
	h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(earlier, true, nil).Once()
	h.threads.EXPECT().Open(mock.Anything, ada, goProject.Key, time.Time{}, 50).
		Return([]session.Thread{pairing, benchmarks}, nil).Once()
}

// unchanged has the unit of work that writes the end read again the earlier summary of due and
// the open threads the model was shown, as they were.
func (h *harness) unchanged() {
	h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(earlier, true, nil).Once()
	h.threads.EXPECT().Get(mock.Anything, ada, []int64{201, 202}).Return([]session.Thread{pairing, benchmarks}, nil).Once()
}

// answers has the strong model answer text, and returns the request it was asked.
func (h *harness) answers(t *testing.T, text string) *model.Request {
	t.Helper()
	var asked model.Request
	h.registry.EXPECT().Model(model.Strong).Return(h.strong, nil)
	h.strong.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, req model.Request) (model.Response, error) {
			require.NoError(t, store.Outside(ctx), "the model is asked outside any unit of work")
			asked = req
			return model.Response{Text: text}, nil
		})
	return &asked
}

func TestAnEndIsAskedForASessionWithATurnItsLastEndDidNotCover(t *testing.T) {
	h := newHarness(t)
	h.sessions.EXPECT().Find(mock.Anything, ada, key).Return(due, nil)
	h.sessions.EXPECT().AskEnd(mock.Anything, ada, key, 4).Return(true, nil)
	h.waker.EXPECT().Wake(session.WorkName).Return()

	require.NoError(t, h.ender.AskEnd(t.Context(), ada, session.End{Session: key, TurnCount: 4}))
}

func TestAnEndAskedAgainForTheTurnsItCoveredChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.sessions.EXPECT().Find(mock.Anything, ada, key).Return(session.Session{
		ID: 5, Key: key, TurnsReceived: 4, TurnsEnded: 4,
	}, nil)

	require.NoError(t, h.ender.AskEnd(t.Context(), ada, session.End{Session: key, TurnCount: 4}))
}

func TestAnEndAskedForASessionWithoutATurnChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.sessions.EXPECT().Find(mock.Anything, ada, key).Return(session.Session{}, session.ErrSessionNotFound)

	require.NoError(t, h.ender.AskEnd(t.Context(), ada, session.End{Session: key, TurnCount: 4}))
}

func TestAnEndAskedIsRefusedWithoutItsSessionOrItsTurnCount(t *testing.T) {
	h := newHarness(t)

	require.ErrorIs(t, h.ender.AskEnd(t.Context(), ada, session.End{Session: key}), session.ErrInvalidEnd)
}

func TestAnEndAskedFailsWithTheSessions(t *testing.T) {
	h := newHarness(t)
	h.sessions.EXPECT().Find(mock.Anything, ada, key).Return(session.Session{}, errFailed).Once()
	require.ErrorIs(t, h.ender.AskEnd(t.Context(), ada, session.End{Session: key, TurnCount: 4}), errFailed)

	h.sessions.EXPECT().Find(mock.Anything, ada, key).Return(due, nil).Once()
	h.sessions.EXPECT().AskEnd(mock.Anything, ada, key, 4).Return(false, errFailed)
	require.ErrorIs(t, h.ender.AskEnd(t.Context(), ada, session.End{Session: key, TurnCount: 4}), errFailed)
}

func TestAnEndWritesTheSummaryTheThreadsAndTheFactsInOneUnitOfWork(t *testing.T) {
	h := newHarness(t)
	h.covers(due, []journal.Entry{parsed, decided}, 2)
	h.context()
	asked := h.answers(t, answer)
	h.unchanged()
	summaryText := "Moved the parser to its own package. Kept one commit per concern."
	h.summaries.EXPECT().Add(mock.Anything, ada, session.Summary{
		Session: key, Machine: 7, Project: goProject, Text: summaryText, CreatedAt: now,
	}).Return(301, nil)
	h.documents.EXPECT().Put(mock.Anything, ada, search.Document{
		ID: 301, Kind: store.KindSessionSummary,
		Project: goProject.Key, Organization: goProject.Organization, Session: key, CreatedAt: now, Text: summaryText,
		FirstLine: "Moved the parser to its own package.", Live: true,
	}).Return(nil)
	h.threads.EXPECT().Close(mock.Anything, ada, []int64{201}, key).Return(nil)
	h.documents.EXPECT().SetLive(mock.Anything, ada, int64(201), false, records.State("")).Return(nil)
	left := session.Thread{
		Session: key, Machine: 7, Project: goProject, Subject: "Parser benchmarks",
		Text: "The benchmarks of the parser are not run yet.", CreatedAt: now,
	}
	h.threads.EXPECT().Add(mock.Anything, ada, left).Return(302, nil)
	h.documents.EXPECT().Put(mock.Anything, ada, search.Document{
		ID: 302, Kind: store.KindThread,
		Project: goProject.Key, Organization: goProject.Organization, Session: key, CreatedAt: now,
		Text: "Parser benchmarks\nThe benchmarks of the parser are not run yet.", FirstLine: "Parser benchmarks",
		Live: true,
	}).Return(nil)
	h.drafts.EXPECT().Add(mock.Anything, ada, knowledge.Draft{
		Statement: "The parser of the project lives in internal/parse.",
		Place:     records.Place{Level: records.LevelProject, Key: goProject.Key}, Project: goProject,
		Nature: records.NaturePointer, Origin: records.OriginObserved, Why: "The session moved it there.",
		Sources: []int64{101}, CreatedAt: now,
	}).Return(401, nil)
	h.drafts.EXPECT().Add(mock.Anything, ada, knowledge.Draft{
		Statement: "The user wants one commit per concern.",
		Place:     records.Place{Level: records.LevelUser}, Project: goProject, Nature: records.NaturePreference,
		Origin: records.OriginSaidByUser, Why: "The user asked for it.", Sources: []int64{102}, CreatedAt: now,
	}).
		Return(402, nil)
	ended := h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil)
	h.waker.EXPECT().Wake(knowledge.MergeWorkName).Return().NotBefore(ended.Call).Once()

	require.NoError(t, h.ender.End(t.Context(), ada, 5))

	assert.NotEmpty(t, asked.System)
	assert.Positive(t, asked.MaxOutputTokens)
	assert.Equal(t, ada, asked.Person, "the work of the person of the session")
	assert.Equal(t, 5*time.Minute, asked.Timeout)
	assert.True(t, json.Valid(asked.Schema))
	var input map[string]any
	require.NoError(t, json.Unmarshal([]byte(asked.Prompt), &input))
	assert.Equal(t, map[string]any{
		"project": goProject.Key,
		"entries": []any{
			map[string]any{
				"id": "101", "genre": "change", "line": parsed.Line, "why": parsed.Why,
				"files": []any{"internal/parse/parse.go"},
			},
			map[string]any{
				"id": "102", "genre": "decision", "line": decided.Line, "why": decided.Why,
				"files": []any{},
			},
		},
		"earlier_summary": "Earlier.",
		"open_threads": []any{
			map[string]any{"id": "201", "subject": pairing.Subject, "text": pairing.Text},
			map[string]any{"id": "202", "subject": benchmarks.Subject, "text": benchmarks.Text},
		},
	}, input)
}

func TestTheFirstEndOfASessionReadsNoEarlierSummary(t *testing.T) {
	h := newHarness(t)
	first := due
	first.TurnsEnded = 0
	h.covers(first, []journal.Entry{parsed}, 2)
	h.threads.EXPECT().Open(mock.Anything, ada, goProject.Key, time.Time{}, 50).Return(nil, nil)
	asked := h.answers(t, `{"summary": "Moved the parser.", "threads_closed": [], "threads_left": [], "facts": []}`)
	h.summaries.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(301, nil)
	h.documents.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(nil)
	h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5))

	var input map[string]any
	require.NoError(t, json.Unmarshal([]byte(asked.Prompt), &input))
	assert.NotContains(t, input, "earlier_summary")
	assert.Equal(t, []any{}, input["open_threads"])
}

func TestAnEndOfASessionEndedBeforeWithoutASummaryLeftShowsNone(t *testing.T) {
	h := newHarness(t)
	h.covers(due, []journal.Entry{parsed}, 2)
	h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(session.Summary{}, false, nil).Twice()
	h.threads.EXPECT().Open(mock.Anything, ada, goProject.Key, time.Time{}, 50).Return(nil, nil)
	asked := h.answers(t, `{"summary": "Moved the parser.", "threads_closed": [], "threads_left": [], "facts": []}`)
	h.summaries.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(301, nil)
	h.documents.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(nil)
	h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5))

	var input map[string]any
	require.NoError(t, json.Unmarshal([]byte(asked.Prompt), &input))
	assert.NotContains(t, input, "earlier_summary")
}

func TestAnEndWithoutAnEntryCallsNoModelAndSetsTheTurnsEndedAlone(t *testing.T) {
	h := newHarness(t)
	h.covers(due, nil, 2)
	h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5))
}

func TestAnEndThatIsNotDueChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(session.Session{
		ID: 5, Key: key, Last: now,
		TurnsReceived: 4, TurnsEnded: 4,
	}, nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5))
}

func TestAnEndWaitsForThePendingTracesOfItsSession(t *testing.T) {
	h := newHarness(t)
	h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(due, nil)
	h.traces.EXPECT().Pending(mock.Anything, ada, key).Return(1, nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5))
}

func TestAnEndAfterTheSilenceOfItsSession(t *testing.T) {
	h := newHarness(t)
	silent := session.Session{ID: 5, Key: key, Project: goProject, Last: now.Add(-session.Silence), TurnsReceived: 3}
	h.covers(silent, nil, 2)
	h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 3).Return(nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5))
}

func TestAnEndOfASessionTheReadDidNotFindFails(t *testing.T) {
	h := newHarness(t)
	h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(session.Session{}, session.ErrSessionNotFound)

	require.ErrorIs(t, h.ender.End(t.Context(), ada, 5), session.ErrSessionNotFound)
}

func TestAnEndWritesNothingWhenItsSessionChangedSinceItsRead(t *testing.T) {
	// entries has the unit of work that writes the end read the session and its entries again.
	entries := func(h *harness, read ...journal.Entry) {
		h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(due, nil).Once()
		h.entries.EXPECT().OfTurns(mock.Anything, ada, key, 2, 4).Return(read, nil).Once()
	}
	rewritten := decided
	rewritten.Why = "The user asked for it, in other words."
	cases := map[string]func(h *harness){
		"ended meanwhile": func(h *harness) {
			ended := due
			ended.TurnsEnded = 4
			h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(ended, nil).Once()
		},
		"an entry forgotten meanwhile": func(h *harness) {
			entries(h, decided)
		},
		"an entry written meanwhile": func(h *harness) {
			entries(h, parsed, decided, journal.Entry{ID: 103})
		},
		"an entry rewritten meanwhile": func(h *harness) {
			entries(h, parsed, rewritten)
		},
		"the earlier summary forgotten meanwhile": func(h *harness) {
			entries(h, parsed, decided)
			h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(session.Summary{}, false, nil).Once()
		},
		"the earlier summary rewritten meanwhile": func(h *harness) {
			entries(h, parsed, decided)
			h.summaries.EXPECT().Latest(mock.Anything, ada, key).
				Return(session.Summary{ID: 90, Session: key, Text: "Earlier, in other words."}, true, nil).Once()
		},
		"an open thread forgotten meanwhile": func(h *harness) {
			entries(h, parsed, decided)
			h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(earlier, true, nil).Once()
			h.threads.EXPECT().Get(mock.Anything, ada, []int64{201, 202}).Return([]session.Thread{benchmarks}, nil).Once()
		},
		"an open thread rewritten meanwhile": func(h *harness) {
			entries(h, parsed, decided)
			h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(earlier, true, nil).Once()
			moved := pairing
			moved.Subject = "Pairing behind a proxy"
			h.threads.EXPECT().Get(mock.Anything, ada, []int64{201, 202}).Return([]session.Thread{moved, benchmarks}, nil).Once()
		},
	}
	for name, changed := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.covers(due, []journal.Entry{parsed, decided}, 1)
			h.context()
			h.answers(t, answer)
			changed(h)

			require.NoError(t, h.ender.End(t.Context(), ada, 5))
		})
	}
}

func TestAnEndLeavesTheTurnsAResumedSessionReceivedMeanwhileToItsNextEnd(t *testing.T) {
	h := newHarness(t)
	h.covers(due, []journal.Entry{parsed}, 1)
	h.context()
	h.answers(t, `{"summary": "Moved the parser.", "threads_closed": [], "threads_left": [], "facts": []}`)
	resumed := due
	resumed.TurnsReceived, resumed.Last = 6, now
	h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(resumed, nil).Once()
	h.entries.EXPECT().OfTurns(mock.Anything, ada, key, 2, 4).Return([]journal.Entry{parsed}, nil).Once()
	h.unchanged()
	h.summaries.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(301, nil)
	h.documents.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(nil)
	h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5), "the traces of turns 5 and 6, pending, do not hold it back")
}

func TestAnEndAskedForTurnsNotReceivedYetWaitsForTheTracesOfThoseThatCameMeanwhile(t *testing.T) {
	// asked is due, asked for 4 turns when the server had received 3.
	asked := due
	asked.TurnsReceived = 3
	received := asked
	received.TurnsReceived = 4
	cases := map[string]struct {
		pending int
		err     error
		written bool
	}{
		"its trace pending":         {pending: 1},
		"its entry written":         {written: true},
		"the traces failing a read": {err: errFailed},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.covers(asked, []journal.Entry{parsed}, 1)
			h.context()
			h.answers(t, `{"summary": "Moved the parser.", "threads_closed": [], "threads_left": [], "facts": []}`)
			h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(received, nil).Once()
			h.traces.EXPECT().Pending(mock.Anything, ada, key).Return(c.pending, c.err).Once()
			if c.written {
				h.entries.EXPECT().OfTurns(mock.Anything, ada, key, 2, 4).Return([]journal.Entry{parsed}, nil).Once()
				h.unchanged()
				h.summaries.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(301, nil)
				h.documents.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(nil)
				h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil)
			}

			err := h.ender.End(t.Context(), ada, 5)

			require.ErrorIs(t, err, c.err)
		})
	}
}

func TestAnEndTooLongForTheModelCoversTheTurnsOfTheFirstHalfOfItsEntries(t *testing.T) {
	h := newHarness(t)
	long := due
	long.TurnsReceived, long.EndAsked = 6, 6
	tested := journal.Entry{ID: 103, Session: key, Turn: 5, Line: "Tested the parser."}
	again := journal.Entry{ID: 104, Session: key, Turn: 5, Line: "Tested the parser again."}
	shipped := journal.Entry{ID: 105, Session: key, Turn: 6, Line: "Shipped the parser."}
	h.covers(long, []journal.Entry{parsed, tested, again, shipped}, 1)
	h.context()
	h.registry.EXPECT().Model(model.Strong).Return(h.strong, nil)
	var sent [][]string
	h.strong.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, req model.Request) (model.Response, error) {
			var input struct {
				Entries []struct{ ID string } `json:"entries"`
			}
			require.NoError(t, json.Unmarshal([]byte(req.Prompt), &input))
			ids := make([]string, len(input.Entries))
			for i, entry := range input.Entries {
				ids[i] = entry.ID
			}
			sent = append(sent, ids)
			if len(ids) > 1 {
				return model.Response{}, fmt.Errorf("ask: %w", model.ErrPromptTooLong)
			}
			return model.Response{Text: `{"summary": "Moved the parser.", "threads_closed": [], "threads_left": [],
				"facts": [{"statement": "S.", "level": "user", "nature": "rule", "origin": "observed", "why": "",
				"sources": ["101", "103"]}]}`}, nil
		})
	h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(long, nil).Once()
	h.entries.EXPECT().OfTurns(mock.Anything, ada, key, 2, 3).Return([]journal.Entry{parsed}, nil).Once()
	h.unchanged()
	h.summaries.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(301, nil)
	h.documents.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(nil)
	h.drafts.EXPECT().Add(mock.Anything, ada, mock.MatchedBy(func(d knowledge.Draft) bool {
		return assert.Equal(t, []int64{101}, d.Sources, "the sources are among the entries sent")
	})).Return(401, nil)
	h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 3).Return(nil)
	h.waker.EXPECT().Wake(knowledge.MergeWorkName).Return().Once()

	require.NoError(t, h.ender.End(t.Context(), ada, 5))

	assert.Equal(t, [][]string{{"101", "103", "104", "105"}, {"101", "103", "104"}, {"101"}}, sent,
		"a half keeps every entry of the turn it ends on")
}

func TestAnEndOfOneEntryTooLongForTheModelFails(t *testing.T) {
	h := newHarness(t)
	h.covers(due, []journal.Entry{parsed}, 1)
	h.context()
	h.registry.EXPECT().Model(model.Strong).Return(h.strong, nil)
	h.strong.EXPECT().Complete(mock.Anything, mock.Anything).Return(model.Response{}, model.ErrPromptTooLong).Once()

	require.ErrorIs(t, h.ender.End(t.Context(), ada, 5), model.ErrPromptTooLong)
}

func TestAnEndClosesTheThreadsStillOpenAlone(t *testing.T) {
	h := newHarness(t)
	h.covers(due, []journal.Entry{parsed}, 2)
	h.context()
	h.answers(t, `{"summary": "Moved the parser.", "threads_closed": ["202", "201"], "threads_left": [], "facts": []}`)
	h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(earlier, true, nil).Once()
	closed := benchmarks
	closed.Closed, closed.ClosedBy = true, records.SessionKey{Agent: "claude-code", ID: "z9"}
	h.threads.EXPECT().Get(mock.Anything, ada, []int64{201, 202}).Return([]session.Thread{pairing, closed}, nil)
	h.summaries.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(301, nil)
	h.documents.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(nil)
	h.threads.EXPECT().Close(mock.Anything, ada, []int64{201}, key).Return(nil)
	h.documents.EXPECT().SetLive(mock.Anything, ada, int64(201), false, records.State("")).Return(nil)
	h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil)

	require.NoError(t, h.ender.End(t.Context(), ada, 5))
}

func TestAnEndFailsWithAnAnswerOutsideItsSchema(t *testing.T) {
	cases := map[string]string{
		"not json":       `the session moved the parser`,
		"no summary":     `{"summary": " ", "threads_closed": [], "threads_left": [], "facts": []}`,
		"another field":  `{"summary": "Moved.", "threads": [], "threads_closed": [], "threads_left": [], "facts": []}`,
		"another level":  `{"summary": "Moved.", "facts": [{"statement": "S.", "level": "team", "nature": "rule", "origin": "observed"}]}`,
		"another nature": `{"summary": "Moved.", "facts": [{"statement": "S.", "level": "user", "nature": "how it works", "origin": "observed"}]}`,
		"another origin": `{"summary": "Moved.", "facts": [{"statement": "S.", "level": "user", "nature": "rule", "origin": "said by user"}]}`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.covers(due, []journal.Entry{parsed}, 1)
			h.context()
			h.answers(t, text)

			err := h.ender.End(t.Context(), ada, 5)

			require.ErrorIs(t, err, model.ErrFailed)
			assert.NotContains(t, err.Error(), "parser", "the error says nothing of what the answer holds")
		})
	}
}

func TestAnEndFailsWithItsModel(t *testing.T) {
	h := newHarness(t)
	h.covers(due, []journal.Entry{parsed}, 1)
	h.context()
	h.registry.EXPECT().Model(model.Strong).Return(h.strong, nil)
	h.strong.EXPECT().Complete(mock.Anything, mock.Anything).Return(model.Response{}, model.ErrUnavailable)

	require.ErrorIs(t, h.ender.End(t.Context(), ada, 5), model.ErrUnavailable)
}

func TestAnEndFailsWithoutAStrongModel(t *testing.T) {
	h := newHarness(t)
	h.covers(due, []journal.Entry{parsed}, 1)
	h.context()
	h.registry.EXPECT().Model(model.Strong).Return(nil, model.ErrUnknownRole)

	require.ErrorIs(t, h.ender.End(t.Context(), ada, 5), model.ErrUnknownRole)
}

func TestAnEndFailsWithTheRepositoriesOfItsRead(t *testing.T) {
	cases := map[string]func(h *harness){
		"the session": func(h *harness) {
			h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(session.Session{}, errFailed)
		},
		"the traces": func(h *harness) {
			h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(due, nil)
			h.traces.EXPECT().Pending(mock.Anything, ada, key).Return(0, errFailed)
		},
		"the entries": func(h *harness) {
			h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(due, nil)
			h.traces.EXPECT().Pending(mock.Anything, ada, key).Return(0, nil)
			h.entries.EXPECT().OfTurns(mock.Anything, ada, key, 2, 4).Return(nil, errFailed)
		},
		"the earlier summary": func(h *harness) {
			h.covers(due, []journal.Entry{parsed}, 1)
			h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(session.Summary{}, false, errFailed)
		},
		"the open threads": func(h *harness) {
			h.covers(due, []journal.Entry{parsed}, 1)
			h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(session.Summary{}, false, nil)
			h.threads.EXPECT().Open(mock.Anything, ada, goProject.Key, time.Time{}, 50).Return(nil, errFailed)
		},
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			fail(h)

			require.ErrorIs(t, h.ender.End(t.Context(), ada, 5), errFailed)
		})
	}
}

func TestAnEndFailsWithTheRepositoriesOfItsWrite(t *testing.T) {
	// Each case fails one write of the end, those before it done.
	steps := []func(h *harness) *mock.Call{
		func(h *harness) *mock.Call {
			return h.sessions.EXPECT().Get(mock.Anything, ada, int64(5)).Return(due, nil).Once()
		},
		func(h *harness) *mock.Call {
			return h.entries.EXPECT().OfTurns(mock.Anything, ada, key, 2, 4).Return([]journal.Entry{parsed}, nil).Once()
		},
		func(h *harness) *mock.Call {
			return h.summaries.EXPECT().Latest(mock.Anything, ada, key).Return(earlier, true, nil).Once()
		},
		func(h *harness) *mock.Call {
			return h.threads.EXPECT().Get(mock.Anything, ada, []int64{201, 202}).
				Return([]session.Thread{pairing, benchmarks}, nil).Once()
		},
		func(h *harness) *mock.Call {
			return h.summaries.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(301, nil).Call
		},
		func(h *harness) *mock.Call {
			return h.documents.EXPECT().Put(mock.Anything, ada, mock.MatchedBy(isKind(store.KindSessionSummary))).
				Return(nil).Call
		},
		func(h *harness) *mock.Call {
			return h.threads.EXPECT().Close(mock.Anything, ada, []int64{201}, key).Return(nil).Call
		},
		func(h *harness) *mock.Call {
			return h.documents.EXPECT().SetLive(mock.Anything, ada, int64(201), false, records.State("")).Return(nil).Call
		},
		func(h *harness) *mock.Call {
			return h.threads.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(302, nil).Call
		},
		func(h *harness) *mock.Call {
			return h.documents.EXPECT().Put(mock.Anything, ada, mock.MatchedBy(isKind(store.KindThread))).Return(nil).Call
		},
		func(h *harness) *mock.Call {
			return h.drafts.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(401, nil).Call
		},
		func(h *harness) *mock.Call {
			return h.sessions.EXPECT().Ended(mock.Anything, ada, int64(5), 4).Return(nil).Call
		},
	}
	one := `{"summary": "Moved the parser.", "threads_closed": ["201"],
		"threads_left": [{"subject": "Benchmarks", "text": "Run them."}],
		"facts": [{"statement": "The parser lives in internal/parse.", "level": "project", "nature": "pointer",
		"origin": "observed", "why": "Moved there.", "sources": ["101"]}]}`
	for failing := range steps {
		t.Run(stepName(failing), func(t *testing.T) {
			h := newHarness(t)
			h.covers(due, []journal.Entry{parsed}, 1)
			h.context()
			h.answers(t, one)
			for i := range failing {
				steps[i](h)
			}
			call := steps[failing](h)
			failWith(call, errFailed)

			require.ErrorIs(t, h.ender.End(t.Context(), ada, 5), errFailed)
		})
	}
}

// isKind matches the documents of the records of kind.
func isKind(kind store.Kind) func(d search.Document) bool {
	return func(d search.Document) bool { return d.Kind == kind }
}

// failWith has call return err as its last value, its others zero.
func failWith(call *mock.Call, err error) {
	returns := make([]any, len(call.ReturnArguments))
	for i, value := range call.ReturnArguments {
		switch value.(type) {
		case int64:
			returns[i] = int64(0)
		case int:
			returns[i] = 0
		case []session.Thread:
			returns[i] = []session.Thread(nil)
		case []journal.Entry:
			returns[i] = []journal.Entry(nil)
		case session.Session:
			returns[i] = session.Session{}
		case session.Summary:
			returns[i] = session.Summary{}
		case bool:
			returns[i] = false
		default:
			returns[i] = value
		}
	}
	returns[len(returns)-1] = err
	call.Return(returns...)
}

func stepName(i int) string {
	return "write " + string(rune('a'+i))
}
