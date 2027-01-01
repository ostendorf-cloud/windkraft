// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

// Package e2e runs the whole system in one test binary: the server stack, the
// runner and a fake agent, from a new task to done.
package e2e

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func TestMain(m *testing.M) {
	runner.RunGitHook()
	hetznertest.RunProgram()

	testutil.ClearEnvironment()
	code := dbtest.Run(m)
	testutil.Cleanup()
	os.Exit(code)
}
