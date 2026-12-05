//go:build !unix

package claudecode

import "os/exec"

// stopTogether leaves the cancel of cmd to kill claude alone, where there are no process groups.
func stopTogether(*exec.Cmd) {}

// stopLeftovers does nothing, where there are no process groups.
func stopLeftovers(*exec.Cmd) {}
