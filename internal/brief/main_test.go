// SPDX-License-Identifier: Elastic-2.0

package brief_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// TestMain clears the variables of a run and of a Git hook: a test of this
// package runs git.
func TestMain(m *testing.M) { testutil.Main(m) }
