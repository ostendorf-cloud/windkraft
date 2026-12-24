// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"os"
	"testing"
)

func TestClearEnvironment(t *testing.T) {
	// Setenv first: it restores the variables after the test.
	t.Setenv("GIT_DIR", "x")
	t.Setenv("WINDKRAFT_RESULT_FILE", "x")
	t.Setenv("WINDKRAFT_TEST_DATABASE_URL", "x")

	ClearEnvironment()

	for name, kept := range map[string]bool{"GIT_DIR": false, "WINDKRAFT_RESULT_FILE": false, "WINDKRAFT_TEST_DATABASE_URL": true} {
		if _, ok := os.LookupEnv(name); ok != kept {
			t.Errorf("%s is set = %v, want %v", name, ok, kept)
		}
	}
}
