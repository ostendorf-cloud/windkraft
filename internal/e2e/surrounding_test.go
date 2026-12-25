// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func TestLeavesTheSurroundingRepositoryAlone(t *testing.T) {
	testutil.CheckSurroundingRepository(t)
}
