package journal_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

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

func TestModuleRefusesToStartWithoutTheStrongModel(t *testing.T) {
	h := newHarness(t)
	app := fx.New(fx.NopLogger,
		h.supply(registry{}),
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
