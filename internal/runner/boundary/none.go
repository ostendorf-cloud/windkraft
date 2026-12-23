// SPDX-License-Identifier: Elastic-2.0

package boundary

import (
	"context"
	"os/exec"
)

// None runs a command on the host, without a box. A runner uses it only when its
// operator allows work without a boundary.
type None struct{}

// Boxed is false.
func (None) Boxed() bool { return false }

// Probe succeeds: there is nothing to build.
func (None) Probe(context.Context) error { return nil }

// Command runs the program with the environment and directory of the box.
func (None) Command(ctx context.Context, box Box, path string, args ...string) (*Command, error) {
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // the caller chose the program
	cmd.Dir, cmd.Env = box.Dir, box.Env
	return &Command{Cmd: cmd, box: group{}}, nil
}

// group ends a command through its process group.
type group struct{}

func (group) started() {}

func (group) terminate(cmd *exec.Cmd) {
	if cmd.Process != nil {
		terminateGroup(cmd.Process.Pid)
	}
}

func (group) kill(cmd *exec.Cmd) {
	if cmd.Process != nil {
		killGroup(cmd.Process.Pid)
	}
}
