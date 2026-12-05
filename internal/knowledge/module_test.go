package knowledge_test

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/jobs"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/knowledge"
	knowledgesqlite "github.com/hubloo/remember/internal/knowledge/sqlite"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// supplied are what the module of the knowledge needs from the other modules, the runner of the
// work in the background among them.
func supplied(h *harness, models model.Registry) fx.Option {
	return fx.Options(
		knowledgesqlite.Module,
		jobs.Module,
		fx.Supply(
			zerolog.Nop(),
			fx.Annotate(h.store, fx.As(new(store.Store))),
			h.documents,
			fx.Annotate(h.searcher, fx.As(new(search.Searcher))),
			fx.Annotate(keepers{h: h}, fx.As(new(records.Keepers))),
			fx.Annotate(models, fx.As(new(model.Registry))),
			fx.Annotate(jobssqlite.NewLedger(h.db), fx.As(new(jobs.Ledger))),
		),
		fx.Provide(knowledge.AsDropper(func() *fakeDropper { return h.dropper })),
	)
}

func TestTheModuleProvidesOneMemoryAndTheKeeperOfTheFacts(t *testing.T) {
	h := newHarness(t)
	var got struct {
		fx.In

		Knowledge knowledge.Knowledge
		Merger    knowledge.Merger
		Rewriter  knowledge.Rewriter
		Keepers   []records.KindKeeper `group:"records.keepers"`
	}

	fxtest.New(t, supplied(h, registry{model: h.model}), knowledge.Module, fx.Populate(&got)).RequireStart().RequireStop()

	assert.Same(t, got.Knowledge, got.Merger)
	assert.Same(t, got.Knowledge, got.Rewriter)
	require.Len(t, got.Keepers, 1)
	assert.Equal(t, store.KindFact, got.Keepers[0].Kind)
	_, err := got.Knowledge.Forget(t.Context(), h.owner, 999999)
	require.ErrorIs(t, err, records.ErrNotFound)
}

// signalingMerger merges with Merger, and sends the end of each merge on merged.
type signalingMerger struct {
	knowledge.Merger
	merged chan<- error
}

func (m signalingMerger) Merge(ctx context.Context, person, id int64) error {
	err := m.Merger.Merge(ctx, person, id)
	m.merged <- err
	return err
}

func TestTheModuleGivesTheMergesToTheWorkInTheBackground(t *testing.T) {
	h := newHarness(t)
	row := h.addDraft(h.owner, draftOf("The tests run with make test.", records.OriginObserved))
	merged := make(chan error, 1)
	app := fxtest.New(t, supplied(h, registry{model: h.model}), knowledge.Module,
		fx.Decorate(func(m knowledge.Merger) knowledge.Merger { return signalingMerger{Merger: m, merged: merged} }))

	app.RequireStart()
	defer app.RequireStop()

	select {
	case err := <-merged:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the runner merges the draft waiting when the server starts")
	}
	_, err := h.draft(h.owner, row)
	require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
	assert.Len(t, h.active(h.owner, records.PlaceIn(records.LevelProject, goProject)), 1)
}

func TestTheModuleFailsWithoutAStrongModel(t *testing.T) {
	h := newHarness(t)
	var k knowledge.Knowledge

	app := fx.New(supplied(h, registry{err: model.ErrUnknownRole}), knowledge.Module, fx.Populate(&k), fx.NopLogger)

	require.ErrorIs(t, app.Err(), model.ErrUnknownRole)
}
