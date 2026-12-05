//go:build unix

package claudecode

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
)

// stopTogether runs claude in a process group of its own, which the cancel of cmd kills whole: a
// child of claude left alive would hold its output open, and the call with it.
func stopTogether(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return killGroup(cmd)
	}
}

// stopLeftovers kills what is left of the group of cmd once claude exited: a process it started
// and left running would outlive the call.
func stopLeftovers(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = killGroup(cmd)
	}
}

// killGroup kills the process group of cmd.
func killGroup(cmd *exec.Cmd) error {
	// A group that is gone has nothing left to stop.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("stop claude: %w", err)
	}
	return nil
}
