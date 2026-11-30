//go:build !windows

package agent

import (
	"os/exec"
	"syscall"
)

// configureCmd puts the child in its own process group and makes context
// cancellation kill that whole group. `exec.CommandContext` only signals the
// direct child, so `bash -lc "sleep 20"` used to leave `sleep` running after a
// timeout or an Esc-pressed cancel.
func configureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
