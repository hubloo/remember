package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/internal/jobs"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// server is what the server reads of the index, as the domains, Forget and the runner of the work
// in the background ask Fx for it.
type server struct {
	fx.In
	DB        *sql.DB
	Store     store.Store
	Documents store.Repository[search.Documents]
	Searcher  search.Searcher
	Index     search.Index
	Vectors   search.Vectors
	Droppers  []knowledge.Dropper `group:"knowledge.droppers"`
	Runner    jobs.Runner
}

func TestModuleGivesTheIndexToTheDomainsTheSearcherToForgetAndItsWorksToTheRunner(t *testing.T) {
	var s server
	embedder := embeddingtest.NewFake("fake", 8)
	app := fxtest.New(t,
		fx.Supply(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), zerolog.Nop()),
		fx.Supply(fx.Annotate(embedder, fx.As(new(embedding.Embedder)))),
		database.Module,
		storesqlite.Module,
		jobs.Module,
		jobssqlite.Module,
		sqlite.Module,
		fx.Populate(&s),
	)
	app.RequireStart()
	defer app.RequireStop()
	person := sqlitetest.AddPerson(t, s.DB, "owner")

	var forgotten int64
	require.NoError(t, s.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		id, err := tx.IDs().Next(ctx, person, store.KindJournalEntry)
		if err != nil {
			return err
		}
		if forgotten, err = tx.IDs().Next(ctx, person, store.KindJournalEntry); err != nil {
			return err
		}
		if err := s.Documents(tx).Put(ctx, person, search.Document{
			ID: forgotten, Kind: store.KindJournalEntry, Text: "The secret codename.", Live: true,
		}); err != nil {
			return err
		}
		return s.Documents(tx).Put(ctx, person, search.Document{
			ID: id, Kind: store.KindJournalEntry, Text: "The scheduler preempts.", FirstLine: "The scheduler.", Live: true,
		})
	}))
	require.NoError(t, s.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		if err := s.Documents(tx).Delete(ctx, person, forgotten); err != nil {
			return err
		}
		return s.Documents(tx).Forgotten(ctx, person)
	}))

	// The document woke the embedder, and the forget the purge, which the runner ran without
	// waiting for its next poll.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		waiting, err := s.Vectors.Unembedded(t.Context(), person, embedder.Model(), 10)
		assert.NoError(c, err)
		assert.Empty(c, waiting)
		purging, err := s.Index.Purging(t.Context(), 10)
		assert.NoError(c, err)
		assert.Empty(c, purging)
	}, 10*time.Second, 10*time.Millisecond)
	results, err := s.Searcher.Search(t.Context(), person, search.Query{Message: "The scheduler preempts.", Limit: 5})
	require.NoError(t, err)
	require.Len(t, results.Hits, 1, "found by its vector alone")
	assert.Equal(t, "The scheduler.", results.Hits[0].FirstLine)
	require.Len(t, s.Droppers, 1)
	assert.Same(t, s.Searcher, s.Droppers[0])
	aside, err := s.Runner.SetAside(t.Context())
	require.NoError(t, err)
	assert.Empty(t, aside)
}
