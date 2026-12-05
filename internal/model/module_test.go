package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/model"
)

func TestModuleFindsTheFactoriesOfTheImplementations(t *testing.T) {
	var registry model.Registry
	app := fxtest.New(t,
		model.Module,
		fx.Supply(providers(t), models()),
		fx.Provide(model.AsFactory(func() model.Factory { return fakeFactory{kind: "claude-code"} })),
		fx.Provide(model.AsFactory(func() fakeFactory { return fakeFactory{kind: "other-type"} })),
		fx.Populate(&registry),
	)
	app.RequireStart().RequireStop()

	fast, err := registry.Model(model.Fast)

	require.NoError(t, err)
	spec, _ := specOf(t, fast)
	assert.Equal(t, "haiku", spec.Model)
}

func TestModuleRefusesToStartWithATypeNobodyRegistered(t *testing.T) {
	app := fx.New(
		fx.NopLogger,
		model.Module,
		fx.Supply(providers(t), models()),
		fx.Invoke(func(model.Registry) {}),
	)

	require.ErrorIs(t, app.Err(), model.ErrUnknownType)
}
