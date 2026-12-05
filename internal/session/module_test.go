package session_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/jobs"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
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
	sessionsqlite "github.com/hubloo/remember/internal/session/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// bound is how long a test waits for the work in the background, which a busy machine never
// reaches.
const bound = 30 * time.Second

func TestModuleEndsTheSessionsInTheBackgroundAndKeepsTheirRecords(t *testing.T) {
	traces, entries, documents := journalmocks.NewTraces(t), journalmocks.NewEntries(t), searchmocks.NewDocuments(t)
	traces.EXPECT().Pending(mock.Anything, mock.Anything, key).Return(0, nil)
	entries.EXPECT().OfTurns(mock.Anything, mock.Anything, key, 0, 1).Return(nil, nil)
	documents.EXPECT().Put(mock.Anything, mock.Anything, mock.Anything).Return(nil)
	var db *sql.DB
	var s store.Store
	var sessions store.Repository[session.Sessions]
	var ender session.Ender
	var rs records.Records
	app := fxtest.New(t,
		fx.Supply(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), zerolog.Nop()),
		database.Module,
		storesqlite.Module,
		jobssqlite.Module,
		jobs.Module,
		records.Module,
		sessionsqlite.Module,
		session.Module,
		// The repositories of the other domains, and the models.
		fx.Supply(
			store.Repository[journal.Traces](func(store.Tx) journal.Traces { return traces }),
			store.Repository[journal.Entries](func(store.Tx) journal.Entries { return entries }),
			store.Repository[knowledge.Drafts](func(store.Tx) knowledge.Drafts { return knowledgemocks.NewDrafts(t) }),
			store.Repository[search.Documents](func(store.Tx) search.Documents { return documents }),
			fx.Annotate(modelmocks.NewRegistry(t), fx.As(new(model.Registry))),
		),
		fx.Populate(&db, &s, &sessions, &ender, &rs),
	)
	app.RequireStart()
	defer app.RequireStop()
	ada := sqlitetest.AddPerson(t, db, "ada")
	require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		_, err := sessions(tx).Receive(ctx, ada, journal.Turn{Session: key, Index: 1, Project: goProject, ReceivedAt: last})
		return err
	}))

	require.NoError(t, ender.AskEnd(t.Context(), ada, session.End{Session: key, TurnCount: 1}))

	require.Eventually(t, func() bool {
		var ended session.Session
		err := s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			ended, err = sessions(tx).Find(ctx, ada, key)
			return err
		})
		return err == nil && ended.TurnsEnded == 1
	}, bound, 10*time.Millisecond, "the work of the ends writes the end asked")
	ids, err := rs.Restore(t.Context(), ada, []records.Restored{
		{Kind: store.KindSessionSummary, Project: goProject, CreatedAt: last, Text: "Moved the parser."},
		{Kind: store.KindThread, Project: goProject, CreatedAt: last, Text: "Run the benchmarks. They are slow."},
	})
	require.NoError(t, err)
	found, err := rs.Get(t.Context(), ada, ids)
	require.NoError(t, err)
	require.Len(t, found.Records, 2)
	assert.Equal(t, "Moved the parser.", found.Records[0].Text)
	assert.Equal(t, "Run the benchmarks.\nRun the benchmarks. They are slow.", found.Records[1].Text)
}
