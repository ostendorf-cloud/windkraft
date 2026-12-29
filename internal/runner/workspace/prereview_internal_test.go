// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"strings"
	"testing"
)

func TestPreReviewConflictRecords(t *testing.T) {
	t.Parallel()
	id := strings.Repeat("a", 40) + "\x00"
	for _, out := range []string{"", id, id + "\x00\x00message", id + "name\x00", "bad\x00name\x00\x00"} {
		if _, err := conflictPaths(out); err == nil {
			t.Errorf("accepted malformed output %q", out)
		}
	}
	paths, err := conflictPaths(id + "a\nb\x00c\x00\x00message\x00")
	if err != nil || len(paths) != 2 || paths[0].path != "a\nb" || paths[1].path != "c" {
		t.Fatalf("paths %v: %v", paths, err)
	}
}
