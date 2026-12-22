// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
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

// startTerminal starts cmd in a new pseudo terminal and returns both ends. The
// runner keeps the end of the command, tty, open until the command ended: without
// that handle macOS can drop all output of a command that ends quickly while
// other commands run. The caller closes tty then, so that the read of ptmx ends,
// and ptmx last.
func startTerminal(cmd *exec.Cmd, size *pty.Winsize) (ptmx, tty *os.File, err error) {
	ptmx, tty, err = pty.Open()
	if err != nil {
		return nil, nil, err
	}
	if err = pty.Setsize(ptmx, size); err == nil {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		err = cmd.Start()
	}
	if err != nil {
		_, _ = ptmx.Close(), tty.Close()
		return nil, nil, err
	}
	return ptmx, tty, nil
}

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
