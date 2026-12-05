package doctor

import (
	"context"
	"errors"
	"fmt"
)

// agentCheck looks for the program of an agent on the machine.
type agentCheck struct {
	agent Agent
}

// NewAgentCheck returns the check that agent is installed on the machine, named after the agent.
func NewAgentCheck(agent Agent) Check {
	return agentCheck{agent: agent}
}

func (c agentCheck) Name() string { return c.agent.Name() }

func (c agentCheck) Run(ctx context.Context) Result {
	program, err := c.agent.Find(ctx, "")
	switch {
	case errors.Is(err, ErrNotInstalled):
		return Fail(c.agent.Title()+" is not installed: no program of it in the PATH",
			fmt.Sprintf("install %s, then run `remember setup %s`", c.agent.Title(), c.agent.Name()))
	case err != nil:
		return Fail(fmt.Sprintf("%s cannot be read: %v", c.agent.Title(), err),
			fmt.Sprintf("run %s once by hand to see what it says, or install it again", c.agent.Title()))
	}
	return OK(fmt.Sprintf("%s %s at %s", c.agent.Title(), versionOf(program), program.Path))
}

// versionOf is the version of program, or "of an unknown version" when it printed none.
func versionOf(program Program) string {
	if program.Version == "" {
		return "of an unknown version"
	}
	return program.Version
}
