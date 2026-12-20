// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// The list of routes of the read token and the contract say the same: the
// operations that name the security scheme run are the routes of the list.
func TestReadRoutesFollowTheContract(t *testing.T) {
	t.Parallel()

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec: %v", err)
	}
	fromContract := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.Security == nil {
				continue
			}
			for _, req := range *op.Security {
				if _, ok := req["run"]; ok {
					if method != http.MethodGet {
						t.Errorf("%s %s allows the run token, but it is not a GET", method, path)
					}
					fromContract[method+" "+apiBasePath+path] = true
				}
			}
		}
	}
	for pattern := range runReadRoutes {
		if !fromContract[pattern] {
			t.Errorf("%q is open to the read token, but the contract does not say so", pattern)
		}
	}
	for pattern := range fromContract {
		if !runReadRoutes[pattern] {
			t.Errorf("the contract opens %q to the run token, but the list does not", pattern)
		}
	}
	for pattern := range runReadRoutes {
		if !strings.HasPrefix(pattern, "GET ") {
			t.Errorf("%q is not a GET route", pattern)
		}
	}
}
