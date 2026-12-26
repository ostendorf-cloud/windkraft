// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"syscall"
)

func tryLock(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil //nolint:gosec // A file descriptor fits an int.
}

// detach puts the process into a session of its own, so it lives on when
// Claude Code ends and kills the hook with its group.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
