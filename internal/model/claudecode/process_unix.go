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
		// A group that is gone has nothing left to stop.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("stop claude: %w", err)
		}
		return nil
	}
}
