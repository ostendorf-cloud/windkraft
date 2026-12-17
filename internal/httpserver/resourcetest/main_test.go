// SPDX-License-Identifier: Elastic-2.0

// Package resourcetest tests the resource handlers through the real router
// against a real PostgreSQL.
package resourcetest

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}
