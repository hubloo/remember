package journal_test

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func TestModuleProvidesTheJournalTheWriterAndTheKeeperOfTheEntries(t *testing.T) {
	h := newHarness(t)
	h.model.answer = `{"trivial": true}`
	var (
		j       journal.Journal
		w       journal.Writer
		keepers []records.KindKeeper
	)
	app := fxtest.New(t,
		h.supply(registry{strong: h.model}),
		fx.Supply(fx.Annotate(h.waker, fx.As(new(jobs.Waker)))),
		journal.Module,
		fx.Invoke(fx.Annotate(func(ks []records.KindKeeper) { keepers = ks }, fx.ParamTags(records.KeepersGroup))),
		fx.Populate(&j, &w),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, j.Store(t.Context(), h.owner, 7, turnTrace(session, 1)))
	due := h.due(t)
	require.Len(t, due, 1)
	require.NoError(t, w.Write(t.Context(), h.owner, due[0].ID))
	assert.Empty(t, h.due(t))
	require.Len(t, keepers, 1)
	assert.Equal(t, store.KindJournalEntry, keepers[0].Kind)
}

func TestModuleWritesTheTracesItStoresInTheBackground(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	asked := make(chan struct{}, 1)
	h.model.during = func() { asked <- struct{}{} }
	var j journal.Journal
	app := fxtest.New(t,
		h.supply(registry{strong: h.model}),
		fx.Supply(zerolog.Nop(), fx.Annotate(h.ledger, fx.As(new(jobs.Ledger)))),
		jobs.Module,
		journal.Module,
		fx.Populate(&j),
	)
	app.RequireStart()

	// The runner asks for the work at its start, then only once a minute unless it is woken.
	require.NoError(t, j.Store(t.Context(), h.owner, 7, turnTrace(session, 1)))
	select {
	case <-asked:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the runner never asked the model for the entry of the trace")
	}
	// The stop lets the run end.
	app.RequireStop()

	assert.Empty(t, h.due(t))
	assert.Len(t, h.written(t, h.owner, session), 1)
}

func TestModuleRefusesToStartWithoutTheStrongModel(t *testing.T) {
	h := newHarness(t)
	app := fx.New(fx.NopLogger,
		h.supply(registry{}),
		fx.Supply(fx.Annotate(h.waker, fx.As(new(jobs.Waker)))),
		journal.Module,
		fx.Invoke(func(journal.Writer) {}),
	)

	require.ErrorIs(t, app.Err(), model.ErrUnknownRole)
}

// supply gives Fx what the module asks for: the store, the repositories of the harness, and the
// models of models.
func (h *harness) supply(models registry) fx.Option {
	return fx.Supply(
		fx.Annotate(h.store, fx.As(new(store.Store))),
		h.traces, h.entries, h.sessionsRepository(), h.documentsRepository(),
		fx.Annotate(models, fx.As(new(model.Registry))),
	)
}
