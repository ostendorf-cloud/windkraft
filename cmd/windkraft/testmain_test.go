// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
)

func TestMain(m *testing.M) {
	// The tests of the rentals start this binary as hcloud and ssh.
	hetznertest.RunProgram()
	os.Exit(m.Run())
}
