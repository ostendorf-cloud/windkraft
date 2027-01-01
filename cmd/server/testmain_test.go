// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func TestMain(m *testing.M) {
	testutil.ClearEnvironment()
	os.Exit(dbtest.Run(m))
}
