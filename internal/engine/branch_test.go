// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"strings"
	"testing"
)

func TestTitleBranch(t *testing.T) {
	t.Parallel()
	for title, want := range map[string]string{
		"fix(app)!: Save draft":        "fix/save-draft",
		"feat: Add / search":           "feat/add-search",
		"other: R&D":                   "chore/other-r-d",
		"!?":                           "chore/task-23",
		"日本語":                          "chore/task-23",
		"Über Größe":                   "chore/ber-gr-e",
		strings.Repeat("a", 53) + " b": "chore/" + strings.Repeat("a", 53),
	} {
		t.Run(title, func(t *testing.T) {
			if got := titleBranch(title, 23); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
