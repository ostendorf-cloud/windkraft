// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/orchestrator"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// reasonHeader says why the orchestrator does something.
const reasonHeader = "Windkraft-Log-Reason"

// Orchestrator is the gate of the orchestrator as the router needs it.
type Orchestrator interface {
	// Authenticate returns auth.ErrUnauthenticated for a token that is not
	// valid now.
	Authenticate(ctx context.Context, token string) error
	// Handle performs a writing request, given as the request object of the
	// generated server. It returns the status and body of the answer.
	Handle(ctx context.Context, request any, reason string) (int, any, error)
}

// orchestratorReadRoutes lists the routes the token of the orchestrator reads:
// those of a run except the priority groups, and a few more. Everything else is closed to it, also a route
// added later.
var orchestratorReadRoutes = func() map[string]bool {
	out := maps.Clone(runReadRoutes)
	for _, path := range []string{
		"/tasks/{task_id}/usage", "/usage", "/usage/series", "/budgets", "/provider-accounts", "/run-blockers",
		"/inbox/done", "/runs/{run_id}/recording", "/runs/activity", "/runs/endings", "/activity/today",
		"/activity/tasks", "/activity/resources", "/activity/reading", "/orchestrator", "/orchestrator/log",
		"/tasks/{task_id}/opinions",
	} {
		out["GET "+apiBasePath+path] = true
	}
	// The groups of projects stay closed to it. The tasks it reads name their place.
	delete(out, "GET "+apiBasePath+"/priority-groups")
	return out
}()

// orchestratorTurnReadRoutes lists the routes the read token of a turn of the
// orchestrator reads: those of its own token and the conversation. The notes and
// messages are closed to the token of a session outside and to every other run.
var orchestratorTurnReadRoutes = func() map[string]bool {
	out := maps.Clone(orchestratorReadRoutes)
	for _, path := range []string{
		"/orchestrator/messages", "/orchestrator/messages/{message_id}", "/orchestrator/turns", "/orchestrator/rules",
	} {
		out["GET "+apiBasePath+path] = true
	}
	return out
}()

// orchestratorWriteRoutes lists the writes the gate knows. It never hands one
// to the handler of a person.
var orchestratorWriteRoutes = map[string]bool{
	"POST " + apiBasePath + "/tasks":                        true,
	"PATCH " + apiBasePath + "/tasks/{task_id}":             true,
	"POST " + apiBasePath + "/tasks/{task_id}/comments":     true,
	"POST " + apiBasePath + "/tasks/{task_id}/opinions":     true,
	"POST " + apiBasePath + "/tasks/target-release":         true,
	"POST " + apiBasePath + "/tasks/{task_id}/respond":      true,
	"POST " + apiBasePath + "/tasks/{task_id}/pass-on":      true,
	"POST " + apiBasePath + "/tasks/{task_id}/hold":         true,
	"DELETE " + apiBasePath + "/tasks/{task_id}/hold":       true,
	"PUT " + apiBasePath + "/tasks/{task_id}/level":         true,
	"POST " + apiBasePath + "/tasks/{task_id}/cancel":       true,
	"POST " + apiBasePath + "/tasks/{task_id}/retry":        true,
	"POST " + apiBasePath + "/tasks/{task_id}/move":         true,
	"POST " + apiBasePath + "/tasks/{task_id}/rebind":       true,
	"POST " + apiBasePath + "/tasks/{task_id}/start-anyway": true,
	"POST " + apiBasePath + "/runs/{run_id}/stop":           true,
	"PUT " + apiBasePath + "/workflows/{workflow_id}":       true,
	"PUT " + apiBasePath + "/budgets":                       true,
}

// orchestratorPersonRoutes are what a person does with the orchestrator. They
// need a session: no token accepts, declines or takes back, so no model decides
// on its own proposal.
var orchestratorPersonRoutes = map[string]bool{
	"PATCH " + apiBasePath + "/orchestrator":                         true,
	"POST " + apiBasePath + "/orchestrator/token":                    true,
	"DELETE " + apiBasePath + "/orchestrator/token":                  true,
	"POST " + apiBasePath + "/orchestrator/log/{entry_id}/accept":    true,
	"POST " + apiBasePath + "/orchestrator/log/{entry_id}/decline":   true,
	"POST " + apiBasePath + "/orchestrator/log/{entry_id}/take-back": true,
	"POST " + apiBasePath + "/orchestrator/rules":                    true,
	"PATCH " + apiBasePath + "/orchestrator/rules/{rule_id}":         true,
	"DELETE " + apiBasePath + "/orchestrator/rules/{rule_id}":        true,
	"POST " + apiBasePath + "/orchestrator/turns/{turn_id}/retry":    true,

	"POST " + apiBasePath + "/orchestrator/questions/{question_id}/answer": true,
}

// hasOrchestratorToken reports whether an Authorization header holds a bearer
// token with the prefix of the orchestrator.
func hasOrchestratorToken(header string) bool {
	scheme, tok, ok := strings.Cut(header, " ")
	return ok && strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(tok, token.OrchestratorPrefix)
}

// serveOrchestrator answers a request with the token of the orchestrator. The
// token is checked first, so a client without a valid one learns nothing about
// the lists.
func serveOrchestrator(w http.ResponseWriter, r *http.Request, next http.Handler, orch Orchestrator, header, pattern string) {
	if orch == nil {
		WriteProblem(w, r, ErrUnauthenticated)
		return
	}
	_, value, _ := strings.Cut(header, " ")
	switch err := orch.Authenticate(r.Context(), value); {
	case errors.Is(err, auth.ErrUnauthenticated):
		WriteProblem(w, r, ErrUnauthenticated)
		return
	case err != nil:
		WriteProblem(w, r, ErrInternal.WithCause(err))
		return
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case orchestratorPersonRoutes[pattern]:
		WriteProblem(w, r, ErrSessionRequired)
		return
	case read && orchestratorReadRoutes[pattern]:
	case !read && orchestratorWriteRoutes[pattern]:
		if err := orchestrator.CheckReason(r.Header.Get(reasonHeader)); err != nil {
			WriteProblem(w, r, err)
			return
		}
	default:
		WriteProblem(w, r, ErrForbidden)
		return
	}
	next.ServeHTTP(w, r.WithContext(auth.WithOrchestrator(r.Context())))
}

// orchestratorWrites hands every writing operation of the orchestrator to the
// gate, so it never reaches the handler of a person.
func orchestratorWrites(orch Orchestrator) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			if !auth.IsOrchestrator(ctx) || r.Method == http.MethodGet || r.Method == http.MethodHead {
				return next(ctx, w, r, request)
			}
			if orch == nil {
				return nil, ErrForbidden
			}
			status, body, err := orch.Handle(ctx, request, r.Header.Get(reasonHeader))
			if err != nil {
				return nil, err
			}
			raw, err := json.Marshal(body)
			if err != nil {
				return nil, fmt.Errorf("encode the answer: %w", err)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(append(raw, '\n'))
			return nil, nil
		}
	}
}
