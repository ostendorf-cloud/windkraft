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

// The lists of routes of the orchestrator and the contract say the same, and
// every operation the contract does not open to it stays closed, also one added
// later.
func TestOrchestratorRoutesFollowTheContract(t *testing.T) {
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
				if _, ok := req["orchestrator"]; ok {
					fromContract[method+" "+apiBasePath+path] = true
				}
			}
		}
	}
	listed := map[string]bool{}
	for pattern := range orchestratorReadRoutes {
		if !strings.HasPrefix(pattern, "GET ") {
			t.Errorf("%q is not a GET route", pattern)
		}
		listed[pattern] = true
	}
	for pattern := range orchestratorWriteRoutes {
		if strings.HasPrefix(pattern, "GET ") || listed[pattern] {
			t.Errorf("%q is not a write route", pattern)
		}
		listed[pattern] = true
	}
	for pattern := range orchestratorTurnRoutes {
		if strings.HasPrefix(pattern, "GET ") || listed[pattern] {
			t.Errorf("%q is not a write route of a turn", pattern)
		}
		listed[pattern] = true
	}
	// A rule is changed by a person and proposed by the orchestrator.
	both := map[string]bool{
		"POST " + apiBasePath + "/orchestrator/rules":            true,
		"PATCH " + apiBasePath + "/orchestrator/rules/{rule_id}": true,
	}
	for pattern := range listed {
		if !fromContract[pattern] {
			t.Errorf("%q is open to the orchestrator, but the contract does not say so", pattern)
		}
		if orchestratorPersonRoutes[pattern] != both[pattern] {
			t.Errorf("%q is for a person and open to the orchestrator", pattern)
		}
	}
	for pattern := range fromContract {
		if !listed[pattern] {
			t.Errorf("the contract opens %q to the orchestrator, but the lists do not", pattern)
		}
	}
}
