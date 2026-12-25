// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// WorkLeft says what a runner that takes no new work still does, or that its
// machine can be switched off.
func WorkLeft(r gen.Runner) string {
	var parts []string
	count := func(n int, noun string) {
		if n == 1 {
			parts = append(parts, "1 "+noun)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %ss", n, noun))
		}
	}
	count(r.LiveRuns, "run")
	count(r.LiveChecks, "check")
	if len(parts) == 0 {
		return "the machine can be switched off"
	}
	return strings.Join(parts, " and ") + " left"
}
