package claudecode_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

func TestTheModuleProvidesClaudeCodeToTheRegistry(t *testing.T) {
	var registry agent.Registry

	app := fxtest.New(t,
		agent.Module,
		claudecode.Module,
		fx.Supply(agent.Folders{Home: t.TempDir(), State: t.TempDir()}),
		fx.Populate(&registry),
	)
	app.RequireStart().RequireStop()

	got, err := registry.Get("claude-code")
	require.NoError(t, err)
	assert.Equal(t, "claude-code", got.Name())
}
