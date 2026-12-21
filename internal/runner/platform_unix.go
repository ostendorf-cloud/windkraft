// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"os"
	"os/exec"
	"syscall"
)

// resultOpenFlags open the result file read only. The agent controls the path, so a link is
// never followed and a pipe never blocks the open.
const resultOpenFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// PlatformProblem is nil where the runner can run an agent.
func PlatformProblem() error { return nil }

// ownProcessGroup starts the command in a process group of its own, so that
// terminateGroup and killGroup reach it and its children and nothing else. A
// command in a pseudo terminal has one through its session.
func ownProcessGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// terminateGroup asks the process group of the agent to end.
func terminateGroup(pid int) { _ = syscall.Kill(-pid, syscall.SIGTERM) }

// killGroup ends the process group of the agent at once.
func killGroup(pid int) { _ = syscall.Kill(-pid, syscall.SIGKILL) }

// exitCode is the exit code of the agent. A process that a signal ended gets 128 plus the signal.
func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
