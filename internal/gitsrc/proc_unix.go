//go:build unix

// Process control of git on Unix: a timeout kills the whole process group.

package gitsrc

import (
	"os/exec"
	"syscall"
)

// killGroup runs cmd in its own process group and makes a context cancel kill the whole group,
// so a helper git started (git-remote-https) cannot keep running past the timeout.
func killGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
