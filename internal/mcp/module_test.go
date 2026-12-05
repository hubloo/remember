package mcp_test

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/mcp/mocks"
)

func TestModuleProvidesTheServerOfTheSession(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Search(mock.Anything, mcp.Query{Text: "queue", Project: here, Limit: 10}).Return(nil, nil).Once()
	var server *mcp.Server
	fxtest.New(t,
		fx.Supply(here, zerolog.Nop()),
		fx.Provide(func() mcp.Memory { return memory }),
		mcp.Module,
		fx.Populate(&server),
	).RequireStart().RequireStop()

	answer, isError := call(t, serve(t, server), "search", map[string]any{"query": "queue"})

	assert.False(t, isError)
	assert.Equal(t, `nothing found in this project; try other words, or project "all"`, answer, "the project supplied")
}

func TestModuleNeedsTheMemoryAndTheProject(t *testing.T) {
	for name, supplied := range map[string]fx.Option{
		"no memory":  fx.Supply(here, zerolog.Nop()),
		"no project": fx.Options(fx.Supply(zerolog.Nop()), fx.Provide(func() mcp.Memory { return mocks.NewMemory(t) })),
	} {
		app := fx.New(fx.NopLogger, supplied, mcp.Module, fx.Invoke(func(*mcp.Server) {}))

		assert.Error(t, app.Err(), name)
	}
}
