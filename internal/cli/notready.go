// SPDX-License-Identifier: Elastic-2.0

package cli

import "github.com/ostendorf-cloud/windkraft/internal/api/gen"

// NotReadyAdvice says what to do about a runner that is not ready.
func NotReadyAdvice(cause gen.RunnerNotReadyCause) string {
	const again = " The runner checks again every minute."
	switch cause {
	case gen.Login:
		return "Sign git in on the host of the runner, for example with gh auth setup-git." + again
	case gen.HostKey:
		return "Put the right SSH host key of the Git host into known_hosts on the host of the runner." + again
	case gen.Network:
		return "Make the Git host reachable from the host of the runner." + again
	case gen.Disk:
		return "Free space on the disk of the runner or repair it." + again
	case gen.Preflight:
		return "Run windkraft-runner check on the host of the runner and fix what it reports." + again
	}
	return "Read the reason and fix the host of the runner." + again
}
