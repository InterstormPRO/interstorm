//go:build !unix

package officeconvert

import "os/exec"

// isolateProcessGroup is a no-op where process groups are not available;
// exec.CommandContext's own kill still applies.
func isolateProcessGroup(*exec.Cmd) {}

// killProcessGroup kills the wrapper process only.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
