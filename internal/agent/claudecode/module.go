package claudecode

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/agent"
)

// Module provides Claude Code to the agents of agent.Group.
var Module = fx.Module("claudecode",
	fx.Provide(fx.Annotate(New, fx.ResultTags(agent.Group))),
)
