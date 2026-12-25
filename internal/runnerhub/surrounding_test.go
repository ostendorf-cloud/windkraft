// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func TestLeavesTheSurroundingRepositoryAlone(t *testing.T) {
	testutil.CheckSurroundingRepository(t)
}
