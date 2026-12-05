package agent_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/agent"
)

func TestTheModuleGathersTheAgentsOfTheGroup(t *testing.T) {
	claude := named(t, "claude-code")
	var registry agent.Registry

	app := fxtest.New(t,
		agent.Module,
		fx.Provide(fx.Annotate(func() agent.Agent { return claude }, fx.ResultTags(agent.Group))),
		fx.Populate(&registry),
	)
	app.RequireStart().RequireStop()

	got, err := registry.Get("claude-code")
	require.NoError(t, err)
	assert.Same(t, claude, got)
}
