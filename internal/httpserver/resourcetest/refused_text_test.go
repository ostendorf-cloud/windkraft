// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"
	"time"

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

func TestANULCharacterIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.newTask(project.Id, "Text")

	refusedField(t, e, http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "a\x00b"}, "title")
	refusedField(t, e, http.MethodPost, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "a\x00b"}, "body")
	refusedField(t, e, http.MethodPost, "/orchestrator/rules", map[string]any{"text": "a\x00b"}, "text")
	refusedField(t, e, http.MethodPost, "/workflows/import",
		"name: \"a\\0b\"\nsteps:\n  - key: a\n    name: A\n    type: queue\n    outcomes:\n      - key: ok\n        to: next\n", "name")
}

func TestANULCharacterInAWriteOfATurnIsRefused(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.say("Fix it")
	turn := e.take()

	writes := []struct {
		method, path string
		body         map[string]any
		field        string
	}{
		{http.MethodPost, "message", map[string]any{"body": "a\x00b"}, "body"},
		{http.MethodPut, "notes", notes("a\x00b"), "text"},
		{http.MethodPost, "times", map[string]any{"at": e.clock.Now().Add(time.Hour), "note": "a\x00b"}, "note"},
	}
	for _, w := range writes {
		p := expectProblem(t, e.call(w.method, turnPath(turn.Id, w.path), w.body), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, w.field, gen.InvalidFormat)
	}
}
