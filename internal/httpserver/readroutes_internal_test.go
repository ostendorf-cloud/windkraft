// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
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

func TestPersonalRoutesFollowTheContract(t *testing.T) {
	t.Parallel()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			security := spec.Security
			if op.Security != nil {
				security = *op.Security
			}
			for _, req := range security {
				if _, ok := req["token"]; ok && op.OperationID != "getRunnerSignIn" {
					pattern := method + " " + apiBasePath + path
					routes[pattern] = true
					// The price of a server is for the person who is about to buy one, which a read-only
					// token cannot do.
					if method == http.MethodGet && op.OperationID != "getRentalOffer" && !tokenReadRoutes[pattern] {
						t.Errorf("unlisted %s", pattern)
					}
				}
			}
		}
	}
	for pattern := range tokenReadRoutes {
		if !routes[pattern] || !strings.HasPrefix(pattern, "GET ") {
			t.Errorf("unexpected read %s", pattern)
		}
	}
	for pattern := range tokenCreateTasksRoutes {
		if !routes[pattern] {
			t.Errorf("unexpected route %s", pattern)
		}
	}
}

func TestTokenAccess(t *testing.T) {
	t.Parallel()
	const (
		allowed    = ""
		readOnly   = "This token is read only"
		createOnly = "This token may only list projects and create tasks"
		forbidden  = "This token may not use this route"
	)
	for _, tc := range []struct {
		method, pattern string
		read, create    string
	}{
		{"GET", "GET /v1/me/token", allowed, allowed},
		{"HEAD", "GET /v1/projects", allowed, allowed},
		{"GET", "GET /v1/tasks", allowed, createOnly},
		{"POST", "POST /v1/tasks", readOnly, allowed},
		{"POST", "POST /v1/push/subscriptions", readOnly, createOnly},
		{"DELETE", "DELETE /v1/push/subscriptions/{push_subscription_id}", readOnly, createOnly},
		{"GET", "GET /v1/runners/{runner_id}/sign-ins/{sign_in_id}", forbidden, createOnly},
		{"GET", "GET /v1/rentals", allowed, createOnly},
		{"GET", "GET /v1/rentals/{rental_id}", allowed, createOnly},
		{"GET", "GET /v1/rental-offers", forbidden, createOnly},
		{"POST", "POST /v1/rentals", readOnly, createOnly},
		{"POST", "POST /v1/rentals/{rental_id}/stop", readOnly, createOnly},
		{"GET", "", forbidden, createOnly},
	} {
		for access, want := range map[gen.ApiTokenAccess]string{
			"full": allowed, "read": tc.read, "create_tasks": tc.create, "": forbidden, "unknown": forbidden,
		} {
			got := tokenAccess(access, tc.method, tc.pattern)
			if want == allowed {
				if got != nil {
					t.Errorf("%q %s %s: unexpected refusal: %v", access, tc.method, tc.pattern, got)
				}
			} else if got == nil || got.Code != gen.Forbidden || got.Title != want {
				t.Errorf("%q %s %s: got %v, want forbidden with title %q", access, tc.method, tc.pattern, got, want)
			}
		}
	}
}

func TestTokenTaskFields(t *testing.T) {
	t.Parallel()
	handler := tokenFields(func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) { return nil, nil }, "CreateTask")
	for _, state := range []gen.TaskCreateState{"new", "backlog"} {
		desc := "test"
		priority := gen.Priority("normal")
		base := gen.TaskCreate{Title: "test", Description: &desc, Priority: &priority, State: &state}
		check := func(body gen.TaskCreate, access gen.ApiTokenAccess) error {
			ctx := auth.WithAPIToken(t.Context(), auth.APIToken{Access: access})
			_, err := handler(ctx, nil, nil, gen.CreateTaskRequestObject{Body: &body})
			return err
		}
		if err := check(base, gen.AccessCreateTasks); err != nil {
			t.Fatal(err)
		}
		typ := reflect.TypeOf(base)
		for i := range typ.NumField() {
			field := typ.Field(i)
			switch field.Name {
			case "Title", "Description", "ProjectId", "Priority", "State":
				continue
			}
			body := base
			reflect.ValueOf(&body).Elem().Field(i).Set(reflect.New(field.Type.Elem()))
			if err := check(body, gen.AccessCreateTasks); err == nil {
				t.Errorf("%s allowed", field.Name)
			}
			if err := check(body, gen.AccessFull); err != nil {
				t.Errorf("%s: %v", field.Name, err)
			}
		}
	}
}
