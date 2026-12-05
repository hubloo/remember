package agent

import "go.uber.org/fx"

// Group is the group of Fx the implementations of Agent are provided to.
const Group = `group:"agents"`

// Module provides the Registry of the agents the implementations provide to Group. Their Folders
// are provided by whoever assembles the program.
var Module = fx.Module("agent",
	fx.Provide(fx.Annotate(NewRegistry, fx.ParamTags(Group))),
)
