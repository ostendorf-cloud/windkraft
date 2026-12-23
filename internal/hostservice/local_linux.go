// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package hostservice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// maxOutput is how much of the output of a command is kept, as over SSH.
const maxOutput = 1 << 20

// local runs the steps on the machine itself. The service runs as root.
type local struct{}

var _ ops.Remote = local{}

// Root reports true: the service is root.
func (local) Root() bool { return true }

// Close has nothing to end.
func (local) Close() error { return nil }

// Sudo runs a command as root.
func (l local) Sudo(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	return l.Run(ctx, command, stdin)
}

// Run runs a shell command in a process group of its own, which ends as a whole with ctx.
func (local) Run(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command) //nolint:gosec // The commands are the ones of the steps.
	cmd.Dir = "/"
	cmd.Env = append(os.Environ(), "HOME=/root")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var out, errOut limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return ops.Result{}, ctx.Err()
	}
	res := ops.Result{Stdout: out.buf.String(), Stderr: errOut.buf.String()}
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
	default:
		return res, fmt.Errorf("run command: %w", err)
	}
	return res, nil
}

// limitedBuffer keeps the start of the output and drops the rest.
type limitedBuffer struct{ buf bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
