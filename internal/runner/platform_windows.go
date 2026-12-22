// SPDX-License-Identifier: Elastic-2.0

//go:build windows

package runner

import (
	"errors"
	"os"
	"os/exec"

	"github.com/creack/pty"
)

// resultOpenFlags open the result file read only. Windows has no O_NOFOLLOW. The caller checks
// with Lstat that the path is a regular file, and the agent does not run on Windows anyway.
const resultOpenFlags = os.O_RDONLY

// PlatformProblem says why the runner cannot run agents here. The agent runs in a pseudo
// terminal and in its own process group, and Windows offers neither the way the runner uses them.
// The message ends with the address of the guide that explains the supported way.
func PlatformProblem() error {
	return errors.New("the runner cannot run agent sessions on Windows: they need a pseudo terminal " +
		"and a process group, so run the Linux build in WSL 2 instead, see " +
		"https://docs.windkraft.dev/guides/run-a-runner-on-windows")
}

// ownProcessGroup does nothing: no agent starts on Windows.
func ownProcessGroup(*exec.Cmd) {}

// startTerminal fails: there is no pseudo terminal here.
func startTerminal(*exec.Cmd, *pty.Winsize) (ptmx, tty *os.File, err error) {
	return nil, nil, pty.ErrUnsupported
}

// terminateGroup is never reached, because no agent starts on Windows.
func terminateGroup(pid int) { killGroup(pid) }

// killGroup ends the process of the agent. Windows has no process group to signal.
func killGroup(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// exitCode is the exit code of the agent.
func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
