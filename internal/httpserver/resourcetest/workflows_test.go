// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestWorkflowLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.profile("claude-sonnet")

	created := e.workflow("flow", "claude-sonnet", "plan", "build")
	if created.Version != 1 || len(created.Steps) != 2 || created.Steps[0].Key != "plan" || created.Steps[1].Key != "build" {
		t.Fatalf("created = %+v", created)
	}
	// The defaults of the contract are written into the steps.
	if *created.Steps[0].Agent.TimeoutSeconds != 3600 || *created.Steps[0].SkipForUserTasks {
		t.Errorf("defaults missing: %+v", created.Steps[0])
	}

	got := decode[gen.Workflow](t, e.do(http.MethodGet, "/workflows/"+created.Id.String(), nil), http.StatusOK)
	if got.Id != created.Id || got.Steps[1].Key != "build" {
		t.Errorf("get = %+v", got)
	}

	// Replace keeps the order of the new list, bumps the version.
	replace := map[string]any{
		"name": "flow2", "version": created.Version,
		"steps": []map[string]any{agentStep("build", "claude-sonnet"), agentStep("plan", "claude-sonnet"), agentStep("ship", "claude-sonnet")},
	}
	replaced := decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+created.Id.String(), replace), http.StatusOK)
	if replaced.Version != 2 || replaced.Name != "flow2" || len(replaced.Steps) != 3 || replaced.Steps[0].Key != "build" {
		t.Errorf("replaced = %+v", replaced)
	}
}

func TestWorkflowValidationThroughTheAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.profile("claude-sonnet")

	post := func(steps ...map[string]any) gen.Problem {
		t.Helper()
		return expectProblem(t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "w", "steps": steps}), http.StatusBadRequest, gen.ValidationFailed)
	}
	t.Run("unknown agent profile names the profile", func(t *testing.T) {
		p := post(agentStep("a", "missing"))
		expectField(t, p, "steps[0].agent.agent_profile", gen.UnknownAgentProfile)
		if (*p.Errors)[0].Detail == nil || *(*p.Errors)[0].Detail != "missing" {
			t.Errorf("detail = %v", (*p.Errors)[0].Detail)
		}
	})
	t.Run("duplicate key", func(t *testing.T) {
		expectField(t, post(agentStep("a", "claude-sonnet"), agentStep("a", "claude-sonnet")), "steps[1].key", gen.NotUnique)
	})
	t.Run("reserved key", func(t *testing.T) {
		expectField(t, post(agentStep("done", "claude-sonnet")), "steps[0].key", gen.ReservedKey)
	})
	t.Run("unknown outcome target", func(t *testing.T) {
		s := agentStep("a", "claude-sonnet")
		s["outcomes"] = []map[string]any{{"key": "ok", "to": "nowhere"}}
		expectField(t, post(s), "steps[0].outcomes[0].to", gen.UnknownStep)
	})
	t.Run("schema error is reported with its path", func(t *testing.T) {
		s := agentStep("a", "claude-sonnet")
		s["name"] = ""
		expectField(t, post(s), "steps[0].name", gen.TooShort)
	})
	t.Run("not found and bad id", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodGet, "/workflows/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodGet, "/workflows/nope", nil), http.StatusBadRequest, gen.ValidationFailed)
	})
}

func TestWorkflowReplaceConflictAndMissingSteps(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "plan", "build")
	project := e.project("shop", w.Id)
	onBuild := e.task(project.Id, "active", "build")
	onPlan := e.task(project.Id, "active", "plan")
	backlog := e.task(project.Id, "backlog", "")

	body := func(version int, keys ...string) map[string]any {
		steps := []map[string]any{}
		for _, k := range keys {
			steps = append(steps, agentStep(k, "claude-sonnet"))
		}
		return map[string]any{"name": "flow", "version": version, "steps": steps}
	}

	t.Run("stale version", func(t *testing.T) {
		decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), body(1, "plan", "build")), http.StatusOK)
		expectProblem(t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), body(1, "plan", "build")), http.StatusConflict, gen.Conflict)
	})
	t.Run("a task on a removed step needs attention", func(t *testing.T) {
		decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), body(2, "plan")), http.StatusOK)
		state := func(id uuid.UUID) (string, *string) {
			var s string
			var reason *string
			if err := e.pool.QueryRow(t.Context(), "SELECT state, attention_reason FROM tasks WHERE id = $1", id).Scan(&s, &reason); err != nil {
				t.Fatalf("read task: %v", err)
			}
			return s, reason
		}
		if s, r := state(onBuild); s != "needs_attention" || r == nil || *r != "step_missing" {
			t.Errorf("task on a removed step: %s %v", s, r)
		}
		if s, _ := state(onPlan); s != "active" {
			t.Errorf("task on a kept step: %s", s)
		}
		if s, _ := state(backlog); s != "backlog" {
			t.Errorf("backlog task: %s", s)
		}
	})
	t.Run("not found", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPut, "/workflows/"+uuid.NewString(), body(1, "plan")), http.StatusNotFound, gen.NotFound)
	})
	t.Run("invalid steps do not change the workflow", func(t *testing.T) {
		before := decode[gen.Workflow](t, e.do(http.MethodGet, "/workflows/"+w.Id.String(), nil), http.StatusOK)
		bad := body(before.Version, "plan")
		bad["steps"] = []map[string]any{agentStep("plan", "missing")}
		expectProblem(t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), bad), http.StatusBadRequest, gen.ValidationFailed)
		after := decode[gen.Workflow](t, e.do(http.MethodGet, "/workflows/"+w.Id.String(), nil), http.StatusOK)
		if after.Version != before.Version {
			t.Errorf("version moved from %d to %d", before.Version, after.Version)
		}
	})
}

func TestWorkflowExportAndImport(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.profile("claude-sonnet")
	// A workflow with every step type, a multi-line prompt and a skip flag.
	steps := []map[string]any{
		{
			"key": "triage", "name": "Triage", "type": "agent", "skip_for_user_tasks": true,
			"agent":    map[string]any{"agent_profile": "claude-sonnet", "prompt": "Line one.\nLine two.\n"},
			"outcomes": []map[string]any{{"key": "judged", "to": "next"}},
		},
		{
			"key": "approve", "name": "Approve", "type": "human",
			"human":    map[string]any{"kind": "approval", "instruction": "Read it."},
			"outcomes": []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "canceled"}},
		},
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci"}, "max_visits": 3,
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "ready"}},
		},
	}
	original := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "Export me", "steps": steps}), http.StatusCreated)

	rec := e.do(http.MethodGet, "/workflows/"+original.Id.String()+"/export", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/yaml" {
		t.Fatalf("export = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	yaml := rec.Body.String()
	if !strings.HasPrefix(yaml, "name: Export me\nsteps:\n") || !strings.Contains(yaml, "prompt: |") {
		t.Errorf("export is not readable:\n%s", yaml)
	}
	if strings.Index(yaml, "key: triage") > strings.Index(yaml, "name: Triage") {
		t.Errorf("key does not come first:\n%s", yaml)
	}

	imported := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows/import", yaml), http.StatusCreated)
	if imported.Id == original.Id || imported.Name != original.Name || len(imported.Steps) != len(original.Steps) {
		t.Fatalf("imported = %+v", imported)
	}
	for i := range original.Steps {
		a, b := original.Steps[i], imported.Steps[i]
		if a.Key != b.Key || a.Type != b.Type || len(a.Outcomes) != len(b.Outcomes) || *a.SkipForUserTasks != *b.SkipForUserTasks {
			t.Errorf("step %d differs: %+v vs %+v", i, a, b)
		}
	}
	if imported.Steps[0].Agent.Prompt != "Line one.\nLine two.\n" {
		t.Errorf("prompt = %q", imported.Steps[0].Agent.Prompt)
	}

	expectProblem(t, e.do(http.MethodGet, "/workflows/"+uuid.NewString()+"/export", nil), http.StatusNotFound, gen.NotFound)
}

func TestWorkflowImportErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.profile("claude-sonnet")

	tests := []struct {
		name  string
		yaml  string
		field string
		code  gen.FieldErrorCode
	}{
		{"not yaml", "name: [unclosed", "body", gen.InvalidFormat},
		{"not a mapping", "- just\n- a list\n", "body", gen.InvalidFormat},
		{"missing steps", "name: x\n", "steps", gen.Required},
		{"unknown field", "name: x\nbogus: 1\nsteps:\n  - key: a\n    name: A\n    type: queue\n    outcomes:\n      - key: ok\n        to: next\n", "body", gen.InvalidFormat},
		{"unknown profile", "name: x\nsteps:\n  - key: a\n    name: A\n    type: agent\n    agent:\n      agent_profile: nope\n      prompt: p\n    outcomes:\n      - key: ok\n        to: next\n", "steps[0].agent.agent_profile", gen.UnknownAgentProfile},
		{"bad key", "name: x\nsteps:\n  - key: Bad-Key\n    name: A\n    type: queue\n    outcomes:\n      - key: ok\n        to: next\n", "steps[0].key", gen.InvalidFormat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := expectProblem(t, e.do(http.MethodPost, "/workflows/import", tt.yaml), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, tt.field, tt.code)
			if strings.Contains(p.Title+deref(p.Detail), "yaml") {
				t.Errorf("parser text in the answer: %+v", p)
			}
		})
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestWorkflowPagination(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.profile("claude-sonnet")
	for _, n := range []string{"e", "b", "d", "a", "c"} {
		e.workflow(n, "claude-sonnet", "s")
	}
	count, names := pages(t, e, "/workflows", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.WorkflowList](t, rec, http.StatusOK)
		out := make([]string, 0, len(list.Items))
		for _, w := range list.Items {
			out = append(out, w.Name)
		}
		return out, list.NextCursor
	})
	if count != 3 || !slices.Equal(names, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("pages = %d, names = %v", count, names)
	}
}
