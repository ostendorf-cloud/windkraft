// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"net/http"
	"reflect"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

var tokenReadRoutes = map[string]bool{
	"GET /v1/projects/{project_id}/concept":              true,
	"GET /v1/decisions":                                  true,
	"GET /v1/decisions/{decision_id}":                    true,
	"GET /v1/usage/reviews":                              true,
	"GET /v1/usage/reviews/{review_id}":                  true,
	"GET /v1/usage/external":                             true,
	"GET /v1/me":                                         true,
	"GET /v1/me/token":                                   true,
	"GET /v1/projects":                                   true,
	"GET /v1/projects/{project_id}":                      true,
	"GET /v1/projects/{project_id}/board":                true,
	"GET /v1/priority-groups":                            true,
	"GET /v1/releases":                                   true,
	"GET /v1/projects/{project_id}/releases":             true,
	"GET /v1/projects/{project_id}/releases/{release}":   true,
	"GET /v1/workflows":                                  true,
	"GET /v1/workflows/{workflow_id}":                    true,
	"GET /v1/workflows/{workflow_id}/revisions/{number}": true,
	"GET /v1/workflows/{workflow_id}/export":             true,
	"GET /v1/workflows/{workflow_id}/compare":            true,
	"GET /v1/runners":                                    true,
	"GET /v1/runners/{runner_id}":                        true,
	"GET /v1/runners/{runner_id}/metrics":                true,
	"GET /v1/hosts":                                      true,
	"GET /v1/hosts/{host_id}":                            true,
	"GET /v1/hosts/{host_id}/operations/{operation_id}":  true,
	"GET /v1/runner-login":                               true,
	"GET /v1/tasks":                                      true,
	"GET /v1/tasks/similar":                              true,
	"GET /v1/tasks/{task_id}":                            true,
	"GET /v1/tasks/{task_id}/usage":                      true,
	"GET /v1/tasks/{task_id}/opinions":                   true,
	"GET /v1/tasks/{task_id}/comments":                   true,
	"GET /v1/tasks/{task_id}/rounds":                     true,
	"GET /v1/inbox":                                      true,
	"GET /v1/inbox/done":                                 true,
	"GET /v1/sessions":                                   true,
	"GET /v1/sessions/{session_id}":                      true,
	"GET /v1/runs/{run_id}/recording":                    true,
	"GET /v1/runs/{run_id}/terminal":                     true,
	"GET /v1/runs/activity":                              true,
	"GET /v1/runs/endings":                               true,
	"GET /v1/runs/statistics":                            true,
	"GET /v1/runs/statistics/tasks":                      true,
	"GET /v1/activity/today":                             true,
	"GET /v1/activity/tasks":                             true,
	"GET /v1/activity/resources":                         true,
	"GET /v1/activity/reading":                           true,
	"GET /v1/activity/orchestrator":                      true,
	"GET /v1/activity/limits":                            true,
	"GET /v1/scheduler":                                  true,
	"GET /v1/run-blockers":                               true,
	"GET /v1/usage":                                      true,
	"GET /v1/usage/series":                               true,
	"GET /v1/budgets":                                    true,
	"GET /v1/provider-accounts":                          true,
	"GET /v1/settings":                                   true,
	"GET /v1/push/config":                                true,
	"GET /v1/sources":                                    true,
	"GET /v1/sources/{source_id}":                        true,
	"GET /v1/incoming":                                   true,
	"GET /v1/events":                                     true,
	"GET /v1/orchestrator":                               true,
	"GET /v1/orchestrator/log":                           true,
	"GET /v1/orchestrator/messages":                      true,
	"GET /v1/orchestrator/messages/{message_id}":         true,
	"GET /v1/orchestrator/turns":                         true,
	"GET /v1/orchestrator/brief":                         true,
	"GET /v1/orchestrator/rules":                         true,
}

var tokenCreateTasksRoutes = map[string]bool{
	"GET /v1/me/token": true,
	"GET /v1/projects": true,
	"POST /v1/tasks":   true,
}

// The router reports the GET pattern for HEAD requests too.
func tokenAccess(access gen.ApiTokenAccess, method, pattern string) *problem.Error {
	read := method == http.MethodGet || method == http.MethodHead
	switch access {
	case gen.AccessFull:
		return nil
	case gen.AccessRead:
		if read && tokenReadRoutes[pattern] {
			return nil
		}
		if !read {
			return &problem.Error{Code: gen.Forbidden, Title: "This token is read only"}
		}
	case gen.AccessCreateTasks:
		if tokenCreateTasksRoutes[pattern] && ((read && pattern != "POST /v1/tasks") || (method == http.MethodPost && pattern == "POST /v1/tasks")) {
			return nil
		}
		return &problem.Error{Code: gen.Forbidden, Title: "This token may only list projects and create tasks"}
	}
	return ErrForbidden
}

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
