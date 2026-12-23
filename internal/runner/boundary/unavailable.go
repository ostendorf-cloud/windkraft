// SPDX-License-Identifier: Elastic-2.0

package boundary

import "strings"

// Cause says why no box can be built.
type Cause string

// The causes.
const (
	CauseNotLinux  Cause = "not_linux"
	CauseMissing   Cause = "not_installed"
	CauseUnit      Cause = "unit"
	CauseNamespace Cause = "namespace"
	CauseOther     Cause = "other"
)

// Unavailable is why no box can be built. Its text names the cause and the fix.
type Unavailable struct {
	Cause  Cause
	Detail string
}

func (e *Unavailable) Error() string {
	var text string
	switch e.Cause { //nolint:exhaustive // another cause has only its detail
	case CauseNotLinux:
		text = "this system is not Linux, so no box can be built for an agent"
	case CauseMissing:
		text = "bubblewrap (bwrap) is not installed: install the package bubblewrap"
	case CauseUnit:
		text = "the systemd unit of the runner blocks the box: remove the lines RestrictSUIDSGID=true and ProtectKernelTunables=true, then run systemctl daemon-reload and restart the runner"
	case CauseNamespace:
		text = "user namespaces are blocked, on Ubuntu by AppArmor: allow them for /usr/bin/bwrap with an AppArmor profile, as the upgrade guide shows"
	default:
		text = "bubblewrap cannot build a box"
	}
	if e.Detail != "" {
		text += " (" + e.Detail + ")"
	}
	return text
}

// causeOf reads the error output of a failed bwrap.
func causeOf(stderr string) Cause {
	switch {
	case strings.Contains(stderr, "Function not implemented"), strings.Contains(stderr, "Can't mount proc"):
		return CauseUnit
	case strings.Contains(stderr, "uid map"), strings.Contains(stderr, "new namespace"),
		strings.Contains(stderr, "user namespace"), strings.Contains(stderr, "loopback: Failed"):
		return CauseNamespace
	}
	return CauseOther
}
