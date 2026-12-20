// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The runner is copied to many hosts. The decoder of the usage export must not
// pull gRPC or the database driver into it.
func TestRunnerLinksNoGRPCAndNoDatabaseDriver(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list is not available: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "google.golang.org/grpc") || strings.HasPrefix(dep, "github.com/jackc/pgx") {
			t.Errorf("the runner links %s", dep)
		}
	}
}
