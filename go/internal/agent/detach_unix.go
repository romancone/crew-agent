//go:build unix

package agent

import (
	"os/exec"
	"syscall"
)

// detach starts cmd in its own session, so it outlives the spawning process and its terminal.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func terminate(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }

func signalled(err error) (int, bool) {
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), true
		}
	}
	return 0, false
}
