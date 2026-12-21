// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"strings"
	"testing"
)

func TestTitleProblem(t *testing.T) {
	for _, tc := range []struct {
		title string
		bad   bool
	}{
		{"feat(app): overview page", false},
		{"fix: handle 404 page", false},
		{"chore: bump v0.6.0", false},
		{"feat: x (#584)", true},
		{"feat: x (584)", true},
		{"feat: x ( #584 ) ", true},
		{"fix: closes #12", true},
		{"feat: x (#626) (#131)", true},
	} {
		got := TitleProblem(tc.title)
		if (got != "") != tc.bad {
			t.Errorf("TitleProblem(%q) = %q, bad want %v", tc.title, got, tc.bad)
		}
		if tc.bad && !strings.Contains(got, `never holds "#<digits>"`) {
			t.Errorf("TitleProblem(%q) does not name the rule: %q", tc.title, got)
		}
	}
}
