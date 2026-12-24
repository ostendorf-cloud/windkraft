// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// refusedField sends a request and expects the one field the answer names.
func refusedField(t *testing.T, e *env, method, path string, body any, field string) {
	t.Helper()
	p := expectProblem(t, e.do(method, path, body), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, field, gen.InvalidFormat)
}

func TestATypoInANestedFieldIsRefused(t *testing.T) {
	t.Parallel()

	t.Run("the setup of a host", func(t *testing.T) {
		t.Parallel()
		e := newCommandEnv(t)
		hostID, _ := setupHost(t, e)
		body := setupBody()
		body["allowed_repositorys"] = body["allowed_repositories"]
		delete(body, "allowed_repositories")
		refusedField(t, e.env, http.MethodPost, "/hosts/"+hostID.String()+"/operations",
			map[string]any{"kind": "setup", "setup": body}, "setup.allowed_repositorys")
	})
	t.Run("the limits of a task", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		_, project := e.taskFlow()
		task := e.newTask(project.Id, "Limits")
		refusedField(t, e, http.MethodPatch, "/tasks/"+task.Id.String(),
			map[string]any{"limits": map[string]any{"cost_usd": nil, "runs": 1, "run_seconds": nil, "cots": 1}}, "limits.cots")
	})
}
