// SPDX-License-Identifier: Elastic-2.0

package cli

import "os/exec"

// StartDetached starts a program without open streams and does not wait for it.
func StartDetached(program string, args ...string) error {
	// No context: the process outlives the hook that starts it.
	cmd := exec.Command(program, args...) //nolint:gosec,noctx // The command starts itself.
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
