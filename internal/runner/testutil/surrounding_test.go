// SPDX-License-Identifier: Elastic-2.0

package testutil

import "testing"

func TestLeavesTheSurroundingRepositoryAlone(t *testing.T) {
	CheckSurroundingRepository(t)
}
