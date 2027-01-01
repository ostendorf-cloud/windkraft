// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"net/http"
	"reflect"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Keep this list independent so that granting a route to runs or the
// orchestrator cannot grant it to read-only tokens. Unlisted routes,
// including future ones, stay closed.
var tokenReadRoutes = map[string]bool{
	"GET " + apiBasePath + "/projects/{project_id}/concept":              true,
	"GET " + apiBasePath + "/decisions":                                  true,
	"GET " + apiBasePath + "/decisions/{decision_id}":                    true,
	"GET " + apiBasePath + "/usage/reviews":                              true,
	"GET " + apiBasePath + "/usage/reviews/{review_id}":                  true,
	"GET " + apiBasePath + "/usage/external":                             true,
	"GET " + apiBasePath + "/me":                                         true,
	"GET " + apiBasePath + "/me/token":                                   true,
	"GET " + apiBasePath + "/projects":                                   true,
	"GET " + apiBasePath + "/projects/{project_id}":                      true,
	"GET " + apiBasePath + "/projects/{project_id}/board":                true,
	"GET " + apiBasePath + "/priority-groups":                            true,
	"GET " + apiBasePath + "/releases":                                   true,
	"GET " + apiBasePath + "/projects/{project_id}/releases":             true,
	"GET " + apiBasePath + "/projects/{project_id}/releases/{release}":   true,
	"GET " + apiBasePath + "/workflows":                                  true,
	"GET " + apiBasePath + "/workflows/{workflow_id}":                    true,
	"GET " + apiBasePath + "/workflows/{workflow_id}/revisions/{number}": true,
	"GET " + apiBasePath + "/workflows/{workflow_id}/export":             true,
	"GET " + apiBasePath + "/workflows/{workflow_id}/compare":            true,
	"GET " + apiBasePath + "/runners":                                    true,
	"GET " + apiBasePath + "/runners/{runner_id}":                        true,
	"GET " + apiBasePath + "/runners/{runner_id}/metrics":                true,
	"GET " + apiBasePath + "/hosts":                                      true,
	"GET " + apiBasePath + "/hosts/{host_id}":                            true,
	"GET " + apiBasePath + "/hosts/{host_id}/operations/{operation_id}":  true,
	"GET " + apiBasePath + "/rentals":                                    true,
	"GET " + apiBasePath + "/rentals/{rental_id}":                        true,
	"GET " + apiBasePath + "/runner-login":                               true,
	"GET " + apiBasePath + "/tasks":                                      true,
	"GET " + apiBasePath + "/tasks/similar":                              true,
	"GET " + apiBasePath + "/tasks/{task_id}":                            true,
	"GET " + apiBasePath + "/tasks/{task_id}/usage":                      true,
	"GET " + apiBasePath + "/tasks/{task_id}/opinions":                   true,
	"GET " + apiBasePath + "/tasks/{task_id}/comments":                   true,
	"GET " + apiBasePath + "/tasks/{task_id}/rounds":                     true,
	"GET " + apiBasePath + "/inbox":                                      true,
	"GET " + apiBasePath + "/inbox/done":                                 true,
	"GET " + apiBasePath + "/sessions":                                   true,
	"GET " + apiBasePath + "/sessions/{session_id}":                      true,
	"GET " + apiBasePath + "/runs/{run_id}/recording":                    true,
	"GET " + apiBasePath + "/runs/{run_id}/terminal":                     true,
	"GET " + apiBasePath + "/runs/activity":                              true,
	"GET " + apiBasePath + "/runs/endings":                               true,
	"GET " + apiBasePath + "/runs/statistics":                            true,
	"GET " + apiBasePath + "/runs/statistics/tasks":                      true,
	"GET " + apiBasePath + "/activity/today":                             true,
	"GET " + apiBasePath + "/activity/tasks":                             true,
	"GET " + apiBasePath + "/activity/resources":                         true,
	"GET " + apiBasePath + "/activity/reading":                           true,
	"GET " + apiBasePath + "/activity/orchestrator":                      true,
	"GET " + apiBasePath + "/activity/limits":                            true,
	"GET " + apiBasePath + "/scheduler":                                  true,
	"GET " + apiBasePath + "/run-blockers":                               true,
	"GET " + apiBasePath + "/usage":                                      true,
	"GET " + apiBasePath + "/usage/series":                               true,
	"GET " + apiBasePath + "/usage/summary":                              true,
	"GET " + apiBasePath + "/budgets":                                    true,
	"GET " + apiBasePath + "/provider-accounts":                          true,
	"GET " + apiBasePath + "/settings":                                   true,
	"GET " + apiBasePath + "/push/config":                                true,
	"GET " + apiBasePath + "/sources":                                    true,
	"GET " + apiBasePath + "/sources/{source_id}":                        true,
	"GET " + apiBasePath + "/incoming":                                   true,
	"GET " + apiBasePath + "/events":                                     true,
	"GET " + apiBasePath + "/orchestrator":                               true,
	"GET " + apiBasePath + "/orchestrator/log":                           true,
	"GET " + apiBasePath + "/orchestrator/messages":                      true,
	"GET " + apiBasePath + "/orchestrator/messages/{message_id}":         true,
	"GET " + apiBasePath + "/orchestrator/turns":                         true,
	"GET " + apiBasePath + "/orchestrator/brief":                         true,
	"GET " + apiBasePath + "/orchestrator/rules":                         true,
}

// Tokens for creating tasks cannot use any unlisted route, including new ones.
var tokenCreateTasksRoutes = map[string]bool{
	"GET " + apiBasePath + "/me/token": true,
	"GET " + apiBasePath + "/projects": true,
	"POST " + apiBasePath + "/tasks":   true,
}

// The router reports the GET pattern for HEAD requests too.
func tokenAccess(access gen.ApiTokenAccess, method, pattern string) *problem.Error {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	switch access {
	case gen.AccessFull:
		return nil
	case gen.AccessRead:
		if method == http.MethodGet && tokenReadRoutes[pattern] {
			return nil
		}
		if method != http.MethodGet {
			return &problem.Error{Code: gen.Forbidden, Title: "This token is read only"}
		}
	case gen.AccessCreateTasks:
		if tokenCreateTasksRoutes[pattern] && strings.HasPrefix(pattern, method+" ") {
			return nil
		}
		return &problem.Error{Code: gen.Forbidden, Title: "This token may only list projects and create tasks"}
	}
	return ErrForbidden
}

// Compare with a copy of only the allowed fields so new fields are refused by default.
func tokenFields(next gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		if req, ok := request.(gen.CreateTaskRequestObject); ok && auth.APITokenAccess(ctx) == gen.AccessCreateTasks {
			b := req.Body
			allowed := gen.TaskCreate{ProjectId: b.ProjectId, Title: b.Title, Description: b.Description, Priority: b.Priority, State: b.State}
			if !reflect.DeepEqual(*b, allowed) || (b.State != nil && *b.State != "new" && *b.State != "backlog") {
				return nil, &problem.Error{Code: gen.Forbidden, Title: "This token may only set project_id, title, description, priority and state"}
			}
		}
		return next(ctx, w, r, request)
	}
}
