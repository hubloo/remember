package session_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	searchmocks "github.com/hubloo/remember/internal/search/mocks"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/session/mocks"
	"github.com/hubloo/remember/internal/store"
)

const ada = int64(3)

var (
	goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	key       = records.SessionKey{Agent: "claude-code", ID: "a1"}
	errFailed = errors.New("FAILED")
)

// summaryKeeper returns the keeper of the summaries on summaries and documents.
func summaryKeeper(summaries session.Summaries, documents search.Documents) (records.KindKeeper, records.Keeper) {
	k := session.NewSummaryKeeper(
		func(store.Tx) session.Summaries { return summaries },
		func(store.Tx) search.Documents { return documents })
	return k, k.Keeper(nil)
}

// threadKeeper returns the keeper of the threads on threads and documents.
func threadKeeper(threads session.Threads, documents search.Documents) (records.KindKeeper, records.Keeper) {
	k := session.NewThreadKeeper(
		func(store.Tx) session.Threads { return threads },
		func(store.Tx) search.Documents { return documents })
	return k, k.Keeper(nil)
}

var summary = session.Summary{
	ID: 91, Session: key, Machine: 7, Project: goProject,
	Text: "Moved the parser to its own package. The tests pass.", CreatedAt: last,
}

var thread = session.Thread{
	ID: 92, Session: key, Machine: 7, Project: goProject, Subject: "Pairing",
	Text: "The join step fails behind the proxy.", CreatedAt: last,
}

func TestTheSummaryKeeperReadsTheSummariesAsRecords(t *testing.T) {
	summaries := mocks.NewSummaries(t)
	outside := session.Summary{ID: 93, Text: "Outside any project.", CreatedAt: last}
	summaries.EXPECT().Get(mock.Anything, ada, []int64{91, 93, 94}).Return([]session.Summary{summary, outside}, nil)
	kind, keeper := summaryKeeper(summaries, searchmocks.NewDocuments(t))

	got, err := keeper.Get(t.Context(), ada, []int64{91, 93, 94})

	require.NoError(t, err)
	assert.Equal(t, store.KindSessionSummary, kind.Kind)
	assert.Equal(t, []records.Record{
		{
			ID: 91, Kind: store.KindSessionSummary, Level: records.LevelProject, Project: goProject, CreatedAt: last,
			Text: summary.Text,
		},
		{ID: 93, Kind: store.KindSessionSummary, Level: records.LevelUser, CreatedAt: last, Text: outside.Text},
	}, got)
}

func TestTheSummaryKeeperRestoresASummaryWithItsDocument(t *testing.T) {
	summaries, documents := mocks.NewSummaries(t), searchmocks.NewDocuments(t)
	r := records.Restored{
		Kind: store.KindSessionSummary, Project: goProject, CreatedAt: last, Text: summary.Text,
		Session: key,
	}
	summaries.EXPECT().Find(mock.Anything, ada, goProject.Key, last, summary.Text).Return(0, false, nil)
	summaries.EXPECT().Add(mock.Anything, ada, session.Summary{
		Session: key, Project: goProject, Text: summary.Text, CreatedAt: last,
	}).Return(91, nil)
	documents.EXPECT().Put(mock.Anything, ada, search.Document{
		ID: 91, Kind: store.KindSessionSummary,
		Project: goProject.Key, Organization: goProject.Organization, Session: key, CreatedAt: last, Text: summary.Text,
		FirstLine: "Moved the parser to its own package.", Live: true,
	}).Return(nil)
	_, keeper := summaryKeeper(summaries, documents)

	id, err := keeper.Restore(t.Context(), ada, r)

	require.NoError(t, err)
	assert.Equal(t, int64(91), id)
}

func TestTheSummaryKeeperRestoresASummaryItHoldsOnce(t *testing.T) {
	summaries := mocks.NewSummaries(t)
	summaries.EXPECT().Find(mock.Anything, ada, goProject.Key, last, summary.Text).Return(91, true, nil)
	_, keeper := summaryKeeper(summaries, searchmocks.NewDocuments(t))

	id, err := keeper.Restore(t.Context(), ada, records.Restored{
		Kind: store.KindSessionSummary, Project: goProject, CreatedAt: last, Text: summary.Text,
	})

	require.NoError(t, err)
	assert.Equal(t, int64(91), id)
}

func TestTheSummaryKeeperDeletesASummaryWithItsDocument(t *testing.T) {
	summaries, documents := mocks.NewSummaries(t), searchmocks.NewDocuments(t)
	summaries.EXPECT().Get(mock.Anything, ada, []int64{91}).Return([]session.Summary{summary}, nil)
	summaries.EXPECT().Delete(mock.Anything, ada, int64(91)).Return(nil)
	documents.EXPECT().Delete(mock.Anything, ada, int64(91)).Return(nil)
	_, keeper := summaryKeeper(summaries, documents)

	text, err := keeper.Delete(t.Context(), ada, 91)

	require.NoError(t, err)
	assert.Equal(t, records.Text{
		ID: 91, Kind: store.KindSessionSummary, Session: key,
		Fields: map[string]string{records.FieldText: summary.Text},
	}, text)
}

func TestTheSummaryKeeperRewritesTheTextOfASummaryAndOfItsDocument(t *testing.T) {
	summaries, documents := mocks.NewSummaries(t), searchmocks.NewDocuments(t)
	summaries.EXPECT().Get(mock.Anything, ada, []int64{91}).Return([]session.Summary{summary}, nil)
	rewritten := summary
	rewritten.Text = "Moved the parser."
	summaries.EXPECT().Update(mock.Anything, ada, rewritten).Return(nil)
	documents.EXPECT().Put(mock.Anything, ada, mock.MatchedBy(func(d search.Document) bool {
		return d.ID == 91 && d.Text == "Moved the parser." && d.FirstLine == "Moved the parser." && d.Live
	})).Return(nil)
	_, keeper := summaryKeeper(summaries, documents)

	err := keeper.Rewrite(t.Context(), ada, records.Text{
		ID: 91, Kind: store.KindSessionSummary,
		Fields: map[string]string{records.FieldText: "Moved the parser."},
	})

	require.NoError(t, err)
}

func TestTheSummaryKeeperGivesTheTextsAndTheSummariesOfSessions(t *testing.T) {
	summaries := mocks.NewSummaries(t)
	summaries.EXPECT().Get(mock.Anything, ada, []int64{91}).Return([]session.Summary{summary}, nil)
	summaries.EXPECT().OfSessions(mock.Anything, ada, []records.SessionKey{key}).Return([]int64{91}, nil)
	_, keeper := summaryKeeper(summaries, searchmocks.NewDocuments(t))

	texts, err := keeper.Texts(t.Context(), ada, []int64{91})
	require.NoError(t, err)
	assert.Equal(t, []records.Text{{
		ID: 91, Kind: store.KindSessionSummary, Session: key,
		Fields: map[string]string{records.FieldText: summary.Text},
	}}, texts)
	ids, err := keeper.OfSessions(t.Context(), ada, []records.SessionKey{key})
	require.NoError(t, err)
	assert.Equal(t, []int64{91}, ids)
}

func TestTheSummaryKeeperFindsNoSummaryOfAnother(t *testing.T) {
	summaries := mocks.NewSummaries(t)
	summaries.EXPECT().Get(mock.Anything, ada, []int64{91}).Return(nil, nil)
	_, keeper := summaryKeeper(summaries, searchmocks.NewDocuments(t))

	_, err := keeper.Delete(t.Context(), ada, 91)
	require.ErrorIs(t, err, records.ErrNotFound)
	err = keeper.Rewrite(t.Context(), ada, records.Text{ID: 91})
	require.ErrorIs(t, err, records.ErrNotFound)
}

func TestTheSummaryKeeperFailsWithItsRepositories(t *testing.T) {
	restored := records.Restored{Kind: store.KindSessionSummary, CreatedAt: last, Text: summary.Text}
	rewrite := records.Text{ID: 91, Fields: map[string]string{records.FieldText: "Moved."}}
	cases := map[string]struct {
		expect func(s *mocks.Summaries, d *searchmocks.Documents)
		call   func(k records.Keeper) error
	}{
		"get": {
			func(s *mocks.Summaries, _ *searchmocks.Documents) {
				s.EXPECT().Get(mock.Anything, ada, mock.Anything).Return(nil, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Get(t.Context(), ada, []int64{91}); return err },
		},
		"texts": {
			func(s *mocks.Summaries, _ *searchmocks.Documents) {
				s.EXPECT().Get(mock.Anything, ada, mock.Anything).Return(nil, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Texts(t.Context(), ada, []int64{91}); return err },
		},
		"find a summary to restore": {
			func(s *mocks.Summaries, _ *searchmocks.Documents) {
				s.EXPECT().Find(mock.Anything, ada, "", last, summary.Text).Return(0, false, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Restore(t.Context(), ada, restored); return err },
		},
		"add a summary restored": {
			func(s *mocks.Summaries, _ *searchmocks.Documents) {
				s.EXPECT().Find(mock.Anything, ada, "", last, summary.Text).Return(0, false, nil)
				s.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(0, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Restore(t.Context(), ada, restored); return err },
		},
		"index a summary restored": {
			func(s *mocks.Summaries, d *searchmocks.Documents) {
				s.EXPECT().Find(mock.Anything, ada, "", last, summary.Text).Return(0, false, nil)
				s.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(91, nil)
				d.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(errFailed)
			},
			func(k records.Keeper) error { _, err := k.Restore(t.Context(), ada, restored); return err },
		},
		"delete a summary": {
			func(s *mocks.Summaries, _ *searchmocks.Documents) {
				s.EXPECT().Get(mock.Anything, ada, []int64{91}).Return([]session.Summary{summary}, nil)
				s.EXPECT().Delete(mock.Anything, ada, int64(91)).Return(errFailed)
			},
			func(k records.Keeper) error { _, err := k.Delete(t.Context(), ada, 91); return err },
		},
		"delete the document of a summary": {
			func(s *mocks.Summaries, d *searchmocks.Documents) {
				s.EXPECT().Get(mock.Anything, ada, []int64{91}).Return([]session.Summary{summary}, nil)
				s.EXPECT().Delete(mock.Anything, ada, int64(91)).Return(nil)
				d.EXPECT().Delete(mock.Anything, ada, int64(91)).Return(errFailed)
			},
			func(k records.Keeper) error { _, err := k.Delete(t.Context(), ada, 91); return err },
		},
		"read a summary to delete": {
			func(s *mocks.Summaries, _ *searchmocks.Documents) {
				s.EXPECT().Get(mock.Anything, ada, []int64{91}).Return(nil, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Delete(t.Context(), ada, 91); return err },
		},
		"rewrite a summary": {
			func(s *mocks.Summaries, _ *searchmocks.Documents) {
				s.EXPECT().Get(mock.Anything, ada, []int64{91}).Return([]session.Summary{summary}, nil)
				s.EXPECT().Update(mock.Anything, ada, mock.Anything).Return(errFailed)
			},
			func(k records.Keeper) error { return k.Rewrite(t.Context(), ada, rewrite) },
		},
		"index a summary rewritten": {
			func(s *mocks.Summaries, d *searchmocks.Documents) {
				s.EXPECT().Get(mock.Anything, ada, []int64{91}).Return([]session.Summary{summary}, nil)
				s.EXPECT().Update(mock.Anything, ada, mock.Anything).Return(nil)
				d.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(errFailed)
			},
			func(k records.Keeper) error { return k.Rewrite(t.Context(), ada, rewrite) },
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			summaries, documents := mocks.NewSummaries(t), searchmocks.NewDocuments(t)
			c.expect(summaries, documents)
			_, keeper := summaryKeeper(summaries, documents)

			require.ErrorIs(t, c.call(keeper), errFailed)
		})
	}
}

func TestTheThreadKeeperReadsTheThreadsAsRecords(t *testing.T) {
	threads := mocks.NewThreads(t)
	closed := thread
	closed.ID, closed.Closed, closed.ClosedBy = 95, true, records.SessionKey{Agent: "claude-code", ID: "b2"}
	threads.EXPECT().Get(mock.Anything, ada, []int64{92, 95}).Return([]session.Thread{thread, closed}, nil)
	kind, keeper := threadKeeper(threads, searchmocks.NewDocuments(t))

	got, err := keeper.Get(t.Context(), ada, []int64{92, 95})

	require.NoError(t, err)
	assert.Equal(t, store.KindThread, kind.Kind)
	assert.Equal(t, []records.Record{
		{
			ID: 92, Kind: store.KindThread, Level: records.LevelProject, Project: goProject, CreatedAt: last,
			Text: "Pairing\nThe join step fails behind the proxy.",
		},
		{
			ID: 95, Kind: store.KindThread, Level: records.LevelProject, Project: goProject, CreatedAt: last,
			Text: "Pairing\nThe join step fails behind the proxy.\nClosed by a later session.",
		},
	}, got)
}

func TestTheThreadKeeperRestoresAThreadOpenItsFirstSentenceAsItsSubject(t *testing.T) {
	threads, documents := mocks.NewThreads(t), searchmocks.NewDocuments(t)
	text := "The join step fails behind the proxy. Try the direct route."
	threads.EXPECT().Find(mock.Anything, ada, goProject.Key, last, text).Return(0, false, nil)
	threads.EXPECT().Add(mock.Anything, ada, session.Thread{
		Project: goProject,
		Subject: "The join step fails behind the proxy.", Text: text, CreatedAt: last,
	}).Return(92, nil)
	documents.EXPECT().Put(mock.Anything, ada, search.Document{
		ID: 92, Kind: store.KindThread,
		Project: goProject.Key, Organization: goProject.Organization, CreatedAt: last,
		Text: "The join step fails behind the proxy.\n" + text, FirstLine: "The join step fails behind the proxy.",
		Live: true,
	}).Return(nil)
	_, keeper := threadKeeper(threads, documents)

	id, err := keeper.Restore(t.Context(), ada, records.Restored{
		Kind: store.KindThread, Project: goProject,
		CreatedAt: last, Text: text,
	})

	require.NoError(t, err)
	assert.Equal(t, int64(92), id)
}

func TestTheThreadKeeperRestoresAThreadItHoldsOnce(t *testing.T) {
	threads := mocks.NewThreads(t)
	threads.EXPECT().Find(mock.Anything, ada, goProject.Key, last, thread.Text).Return(92, true, nil)
	_, keeper := threadKeeper(threads, searchmocks.NewDocuments(t))

	id, err := keeper.Restore(t.Context(), ada, records.Restored{
		Kind: store.KindThread, Project: goProject,
		CreatedAt: last, Text: thread.Text,
	})

	require.NoError(t, err)
	assert.Equal(t, int64(92), id)
}

func TestTheThreadKeeperDeletesAThreadWithItsDocument(t *testing.T) {
	threads, documents := mocks.NewThreads(t), searchmocks.NewDocuments(t)
	threads.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{thread}, nil)
	threads.EXPECT().Delete(mock.Anything, ada, int64(92)).Return(nil)
	documents.EXPECT().Delete(mock.Anything, ada, int64(92)).Return(nil)
	_, keeper := threadKeeper(threads, documents)

	text, err := keeper.Delete(t.Context(), ada, 92)

	require.NoError(t, err)
	assert.Equal(t, records.Text{
		ID: 92, Kind: store.KindThread, Session: key,
		Fields: map[string]string{records.FieldSubject: "Pairing", records.FieldText: thread.Text},
	}, text)
}

func TestTheThreadKeeperRewritesAThreadAndItsDocumentWhichStaysClosed(t *testing.T) {
	threads, documents := mocks.NewThreads(t), searchmocks.NewDocuments(t)
	closed := thread
	closed.Closed = true
	threads.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{closed}, nil)
	rewritten := closed
	rewritten.Text = "The join step fails."
	threads.EXPECT().Update(mock.Anything, ada, rewritten).Return(nil)
	documents.EXPECT().Put(mock.Anything, ada, mock.MatchedBy(func(d search.Document) bool {
		return d.ID == 92 && d.Text == "Pairing\nThe join step fails." && d.FirstLine == "Pairing" && !d.Live
	})).Return(nil)
	_, keeper := threadKeeper(threads, documents)

	err := keeper.Rewrite(t.Context(), ada, records.Text{
		ID: 92, Kind: store.KindThread,
		Fields: map[string]string{records.FieldText: "The join step fails."},
	})

	require.NoError(t, err)
}

func TestTheThreadKeeperRewritesTheSubjectOfAThread(t *testing.T) {
	threads, documents := mocks.NewThreads(t), searchmocks.NewDocuments(t)
	threads.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{thread}, nil)
	rewritten := thread
	rewritten.Subject = "Joining"
	threads.EXPECT().Update(mock.Anything, ada, rewritten).Return(nil)
	documents.EXPECT().Put(mock.Anything, ada, mock.MatchedBy(func(d search.Document) bool {
		return d.FirstLine == "Joining" && d.Live
	})).Return(nil)
	_, keeper := threadKeeper(threads, documents)

	require.NoError(t, keeper.Rewrite(t.Context(), ada, records.Text{
		ID:     92,
		Fields: map[string]string{records.FieldSubject: "Joining"},
	}))
}

func TestTheThreadKeeperGivesTheTextsAndTheThreadsOfSessions(t *testing.T) {
	threads := mocks.NewThreads(t)
	threads.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{thread}, nil)
	threads.EXPECT().OfSessions(mock.Anything, ada, []records.SessionKey{key}).Return([]int64{92}, nil)
	_, keeper := threadKeeper(threads, searchmocks.NewDocuments(t))

	texts, err := keeper.Texts(t.Context(), ada, []int64{92})
	require.NoError(t, err)
	assert.Equal(t, []records.Text{{
		ID: 92, Kind: store.KindThread, Session: key,
		Fields: map[string]string{records.FieldSubject: "Pairing", records.FieldText: thread.Text},
	}}, texts)
	ids, err := keeper.OfSessions(t.Context(), ada, []records.SessionKey{key})
	require.NoError(t, err)
	assert.Equal(t, []int64{92}, ids)
}

func TestTheThreadKeeperFindsNoThreadOfAnother(t *testing.T) {
	threads := mocks.NewThreads(t)
	threads.EXPECT().Get(mock.Anything, ada, []int64{92}).Return(nil, nil)
	_, keeper := threadKeeper(threads, searchmocks.NewDocuments(t))

	_, err := keeper.Delete(t.Context(), ada, 92)
	require.ErrorIs(t, err, records.ErrNotFound)
	err = keeper.Rewrite(t.Context(), ada, records.Text{ID: 92})
	require.ErrorIs(t, err, records.ErrNotFound)
}

func TestTheThreadKeeperFailsWithItsRepositories(t *testing.T) {
	restored := records.Restored{Kind: store.KindThread, CreatedAt: last, Text: thread.Text}
	rewrite := records.Text{ID: 92, Fields: map[string]string{records.FieldText: "Failed."}}
	cases := map[string]struct {
		expect func(th *mocks.Threads, d *searchmocks.Documents)
		call   func(k records.Keeper) error
	}{
		"get": {
			func(th *mocks.Threads, _ *searchmocks.Documents) {
				th.EXPECT().Get(mock.Anything, ada, mock.Anything).Return(nil, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Get(t.Context(), ada, []int64{92}); return err },
		},
		"texts": {
			func(th *mocks.Threads, _ *searchmocks.Documents) {
				th.EXPECT().Get(mock.Anything, ada, mock.Anything).Return(nil, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Texts(t.Context(), ada, []int64{92}); return err },
		},
		"find a thread to restore": {
			func(th *mocks.Threads, _ *searchmocks.Documents) {
				th.EXPECT().Find(mock.Anything, ada, "", last, thread.Text).Return(0, false, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Restore(t.Context(), ada, restored); return err },
		},
		"add a thread restored": {
			func(th *mocks.Threads, _ *searchmocks.Documents) {
				th.EXPECT().Find(mock.Anything, ada, "", last, thread.Text).Return(0, false, nil)
				th.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(0, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Restore(t.Context(), ada, restored); return err },
		},
		"index a thread restored": {
			func(th *mocks.Threads, d *searchmocks.Documents) {
				th.EXPECT().Find(mock.Anything, ada, "", last, thread.Text).Return(0, false, nil)
				th.EXPECT().Add(mock.Anything, ada, mock.Anything).Return(92, nil)
				d.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(errFailed)
			},
			func(k records.Keeper) error { _, err := k.Restore(t.Context(), ada, restored); return err },
		},
		"read a thread to delete": {
			func(th *mocks.Threads, _ *searchmocks.Documents) {
				th.EXPECT().Get(mock.Anything, ada, []int64{92}).Return(nil, errFailed)
			},
			func(k records.Keeper) error { _, err := k.Delete(t.Context(), ada, 92); return err },
		},
		"delete a thread": {
			func(th *mocks.Threads, _ *searchmocks.Documents) {
				th.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{thread}, nil)
				th.EXPECT().Delete(mock.Anything, ada, int64(92)).Return(errFailed)
			},
			func(k records.Keeper) error { _, err := k.Delete(t.Context(), ada, 92); return err },
		},
		"delete the document of a thread": {
			func(th *mocks.Threads, d *searchmocks.Documents) {
				th.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{thread}, nil)
				th.EXPECT().Delete(mock.Anything, ada, int64(92)).Return(nil)
				d.EXPECT().Delete(mock.Anything, ada, int64(92)).Return(errFailed)
			},
			func(k records.Keeper) error { _, err := k.Delete(t.Context(), ada, 92); return err },
		},
		"rewrite a thread": {
			func(th *mocks.Threads, _ *searchmocks.Documents) {
				th.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{thread}, nil)
				th.EXPECT().Update(mock.Anything, ada, mock.Anything).Return(errFailed)
			},
			func(k records.Keeper) error { return k.Rewrite(t.Context(), ada, rewrite) },
		},
		"index a thread rewritten": {
			func(th *mocks.Threads, d *searchmocks.Documents) {
				th.EXPECT().Get(mock.Anything, ada, []int64{92}).Return([]session.Thread{thread}, nil)
				th.EXPECT().Update(mock.Anything, ada, mock.Anything).Return(nil)
				d.EXPECT().Put(mock.Anything, ada, mock.Anything).Return(errFailed)
			},
			func(k records.Keeper) error { return k.Rewrite(t.Context(), ada, rewrite) },
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			threads, documents := mocks.NewThreads(t), searchmocks.NewDocuments(t)
			c.expect(threads, documents)
			_, keeper := threadKeeper(threads, documents)

			require.ErrorIs(t, c.call(keeper), errFailed)
		})
	}
}

func TestTheFirstSentenceOfATextNamesItOnOneLine(t *testing.T) {
	cases := map[string]string{
		"Moved the parser. The tests pass.":       "Moved the parser.",
		"  Did it work? Yes.":                     "Did it work?",
		"Bumped v1.2.3 of the module! Then left.": "Bumped v1.2.3 of the module!",
		"Pairing fails\nbehind the proxy.":        "Pairing fails",
		"No full stop at all":                     "No full stop at all",
		"Ends here.":                              "Ends here.",
	}
	for text, want := range cases {
		assert.Equal(t, want, session.FirstSentence(text), text)
	}
}
