// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}
