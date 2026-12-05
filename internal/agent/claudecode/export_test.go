package claudecode

import (
	"os/exec"

	"github.com/hubloo/remember/internal/agent"
)

// NewStarting returns Claude Code whose claude, found at binary, is run by start instead: the
// claude of a test, in the process of the test.
func NewStarting(folders agent.Folders, binary string, start func(cmd *exec.Cmd) error) agent.Agent {
	c := NewWith(folders, Options{Binary: binary}).(*claudeCode)
	c.start = start
	return c
}
