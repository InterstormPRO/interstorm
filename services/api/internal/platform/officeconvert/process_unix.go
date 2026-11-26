//go:build unix

package officeconvert

import (
	"os/exec"
	"syscall"
)

// isolateProcessGroup puts a conversion in its own process group.
//
// soffice is a shell wrapper that execs soffice.bin; killing only the wrapper
// on a timeout would leave the real converter running with the temporary
// profile and input still open.
func isolateProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessGroup kills the whole conversion, wrapper and LibreOffice alike.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if pgid, err := syscall.Getpgid(cmd.Process.Pid); err == nil {
		if err := syscall.Kill(-pgid, syscall.SIGKILL); err == nil {
			return
		}
	}
	_ = cmd.Process.Kill()
}
