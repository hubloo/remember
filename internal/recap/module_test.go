package recap_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/recap"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/store"
)

// provided gives Fx what the module needs, from m, but for what leave names.
func provided(m *memory, leave string) fx.Option {
	options := map[string]fx.Option{
		"store":    fx.Provide(func() store.Store { return m }),
		"facts":    fx.Supply(store.Repository[knowledge.Facts](m.factsIn)),
		"threads":  fx.Supply(store.Repository[session.Threads](m.threadsIn)),
		"machines": fx.Provide(func() recap.Machines { return m }),
	}
	delete(options, leave)
	var all []fx.Option
	for _, option := range options {
		all = append(all, option)
	}
	return fx.Options(all...)
}

func TestModuleProvidesTheBuilder(t *testing.T) {
	m := newMemory(t)
	m.addFacts(person, fact(1204, ofUser, records.NaturePreference, daysAgo(1), "Prefers small commits with a clear why."))
	var builder recap.Builder
	fxtest.New(t, provided(m, ""), recap.Module, fx.Populate(&builder)).RequireStart().RequireStop()

	got, err := builder.Build(t.Context(), person, golang)

	require.NoError(t, err)
	assert.Equal(t, fixedBlock+"\n## The user\n- Prefers small commits with a clear why.  #1204\n", got)
}

func TestModuleNeedsTheStoreTheRepositoriesAndTheMachines(t *testing.T) {
	for _, missing := range []string{"store", "facts", "threads", "machines"} {
		app := fx.New(fx.NopLogger, provided(newMemory(t), missing), recap.Module, fx.Invoke(func(recap.Builder) {}))

		assert.Error(t, app.Err(), missing)
	}
}
