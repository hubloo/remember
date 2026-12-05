package recall_test

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/recall"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/mocks"
)

func TestModuleProvidesTheRecallsAndDropsTheForgottenRecordsFromThem(t *testing.T) {
	searcher := mocks.NewSearcher(t)
	searcher.EXPECT().Search(mock.Anything, person, mock.Anything).Return(search.Results{Hits: hits}, nil).Once()
	var recalls recall.Recalls
	var droppers struct {
		fx.In
		All []knowledge.Dropper `group:"knowledge.droppers"`
	}
	app := fxtest.New(t,
		fx.Supply(zerolog.Nop()),
		fx.Provide(func() model.Registry {
			return registry{model.Fast: answering(queries), model.Strong: answering(picks)}
		}),
		fx.Provide(func() search.Searcher { return searcher }),
		recall.Module,
		fx.Populate(&recalls, &droppers),
	)
	app.RequireStart()
	m := turn(3, "pourquoi le commit est refusé ?")
	require.NoError(t, recalls.Start(t.Context(), person, m))
	recall.Settle(recalls)

	require.Len(t, droppers.All, 1)
	require.NoError(t, droppers.All[0].Drop(t.Context(), person, 1204))

	result, err := recalls.Get(t.Context(), person, m.Key())
	require.NoError(t, err)
	require.Len(t, result.Items, 1, "one recalls, dropper and recall alike")
	assert.Equal(t, int64(91002), result.Items[0].ID)
	app.RequireStop()
}

func TestModuleNeedsTheModelsAndTheSearcher(t *testing.T) {
	for name, supplied := range map[string]fx.Option{
		"no models": fx.Provide(func() search.Searcher { return mocks.NewSearcher(t) }),
		"no searcher": fx.Provide(func() model.Registry {
			return registry{model.Fast: answering(queries), model.Strong: answering(picks)}
		}),
	} {
		app := fx.New(fx.NopLogger, fx.Supply(zerolog.Nop()), supplied, recall.Module, fx.Invoke(func(recall.Recalls) {}))

		assert.Error(t, app.Err(), name)
	}
}
