// SPDX-License-Identifier: Elastic-2.0

package cli

import "github.com/ostendorf-cloud/windkraft/internal/api/gen"

// BoxState is the state of the box of a runner in one word, - when the runner
// never said it.
func BoxState(r gen.Runner) string {
	if r.Boundary == nil {
		return "-"
	}
	return string(r.Boundary.State)
}

// BoxAdvice says what the state of the box of a runner means and what to do,
// empty when there is nothing to say: the box is active, or the runner never
// connected.
func BoxAdvice(r gen.Runner) string {
	switch {
	case r.Boundary == nil && r.Version == nil:
		return ""
	case r.Boundary == nil:
		return "This runner is of an earlier release. On Linux its update needs bubblewrap and, on a host set up by hand, a unit without RestrictSUIDSGID and ProtectKernelTunables: see the upgrade guide."
	case r.Boundary.State == gen.RunnerBoundaryStateOff:
		return "Agents run without a box, as the settings of the runner allow: they can read the logins of the runner."
	case r.Boundary.State == gen.RunnerBoundaryStateUnavailable:
		return "The runner cannot build a box and refuses runs."
	}
	return ""
}
