//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

type procHandle struct {
	cmd *exec.Cmd
}

func prepareCommandForTreeKill(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachProcessTree(cmd *exec.Cmd) *procHandle {
	return &procHandle{cmd: cmd}
}

func (h *procHandle) killTree() {
	if h == nil || h.cmd == nil || h.cmd.Process == nil {
		return
	}
	// Negative PID kills the entire process group created via Setpgid.
	if err := syscall.Kill(-h.cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = h.cmd.Process.Kill()
	}
}

func (h *procHandle) close() {}
