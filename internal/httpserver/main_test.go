// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestMain starts one PostgreSQL for the database tests of the package.
func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}
