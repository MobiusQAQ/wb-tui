//go:build windows

package agent

import (
	"os/exec"
	"strconv"
	"syscall"
)

// createNewProcessGroup keeps the child in its own group so a cancel does not
// hit the TUI itself.
const createNewProcessGroup = 0x00000200

// configureCmd makes cancellation kill the whole child tree on Windows.
//
// `exec.CommandContext` only terminates the direct child, so `cmd /c "ping ..."`
// or `powershell ... | child.exe` left grandchildren holding the output pipe;
// Wait() then blocked until those grandchildren exited on their own. taskkill /T
// walks the process tree, and Cmd.WaitDelay bounds the wait for inherited pipes
// even if a stray handle survives.
func configureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		_ = kill.Run()
		// The tree kill above usually wins; ignore "already finished".
		_ = cmd.Process.Kill()
		return nil
	}
}
