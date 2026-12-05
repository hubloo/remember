package records_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func TestModuleReadsAndRestoresThroughTheKeepersOfTheDomains(t *testing.T) {
	m := newMemory()
	var rs records.Records
	var keepers records.Keepers
	app := fxtest.New(t,
		fx.Supply(fx.Annotate(m, fx.As(new(store.Store)))),
		// The modules of the domains that keep a kind.
		fx.Provide(records.AsKeeper(func() records.KindKeeper { return kindKeeper(store.KindFact) })),
		fx.Provide(records.AsKeeper(func() records.KindKeeper { return kindKeeper(store.KindThread) })),
		records.Module,
		fx.Populate(&rs, &keepers),
	)
	app.RequireStart()
	defer app.RequireStop()

	ids, err := rs.Restore(t.Context(), owner, []records.Restored{fact("The server keeps one database.")})
	require.NoError(t, err)
	found, err := rs.Get(t.Context(), owner, ids)

	require.NoError(t, err)
	require.Len(t, found.Records, 1)
	assert.Equal(t, "The server keeps one database.", found.Records[0].Text)
	_, err = keepers.Of(&tx{memory: m}, store.KindThread)
	require.NoError(t, err)
}

func TestModuleRefusesToStartWithTwoKeepersOfOneKind(t *testing.T) {
	app := fx.New(
		fx.NopLogger,
		fx.Supply(fx.Annotate(newMemory(), fx.As(new(store.Store)))),
		fx.Provide(records.AsKeeper(func() records.KindKeeper { return kindKeeper(store.KindFact) })),
		fx.Provide(records.AsKeeper(func() records.KindKeeper { return kindKeeper(store.KindFact) })),
		records.Module,
		fx.Invoke(func(records.Records) {}),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), "two keepers")
}
