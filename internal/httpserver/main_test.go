// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"net/http"
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestMain starts one PostgreSQL for the database tests of the package.
func TestMain(m *testing.M) {
	// Every httptest server that closes also closes the idle connections of the shared transport,
	// which breaks a request of a parallel test. A client on it fails at once, not now and then.
	http.DefaultTransport = brokenTransport{}
	os.Exit(dbtest.Run(m))
}
