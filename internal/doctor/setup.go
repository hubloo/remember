package doctor

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// setupCheck tells whether Remember is set up in an agent: its hooks and its MCP server in the
// settings of the agent, running a program that is there, and the agent's own memory off.
type setupCheck struct {
	agent Agent
}

// NewSetupCheck returns the check that Remember is set up in agent.
func NewSetupCheck(agent Agent) Check {
	return setupCheck{agent: agent}
}

func (setupCheck) Name() string { return "setup" }

func (c setupCheck) Run(ctx context.Context) Result {
	fix := "run `remember setup " + c.agent.Name() + "`"
	status, err := c.agent.Status(ctx)
	if err != nil {
		return Fail(fmt.Sprintf("the settings of %s cannot be read: %v", c.agent.Title(), err), "correct the file it names, then "+fix)
	}
	where := ""
	if len(status.Files) > 0 {
		where = " (" + status.Files[0] + ")"
	}
	if len(status.Programs) == 0 {
		return Fail(c.agent.Title()+" does not run Remember"+where+": nothing of its sessions is remembered", fix)
	}
	var problems []string
	if len(status.Missing) > 0 {
		problems = append(problems, "its hooks miss Remember at "+strings.Join(status.Missing, ", "))
	}
	if !status.Server {
		problems = append(problems, "the MCP server of Remember is not registered")
	}
	if len(status.Programs) > 1 {
		problems = append(problems, "it runs several programs of Remember: "+strings.Join(status.Programs, ", "))
	}
	for _, program := range status.Programs {
		if _, err := exec.LookPath(program); err != nil {
			problems = append(problems, "it runs "+program+", which is not there")
		}
	}
	if len(problems) > 0 {
		return Fail(c.agent.Title()+where+": "+strings.Join(problems, "; "), fix)
	}
	if status.Outdated {
		return Warn(c.agent.Title()+" runs Remember"+where+", but its hooks of Remember are not those this setup installs", fix+" again")
	}
	if status.MemoryOutdated {
		return Warn(c.agent.Title()+" runs Remember"+where+", but its own memory is off only in the sessions whose environment "+
			"leaves it off: the two may remember twice", fix+" again")
	}
	if !status.MemoryOff {
		return Warn(c.agent.Title()+" runs Remember"+where+", but its own memory is on: the two would remember twice", fix)
	}
	return OK(fmt.Sprintf("%s runs the hooks and the MCP server of %s, its own memory off%s", c.agent.Title(), status.Programs[0], where))
}
