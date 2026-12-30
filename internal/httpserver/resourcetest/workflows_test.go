// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestWorkflowLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	created := e.workflow("flow", "plan", "build")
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
		"steps": []map[string]any{agentStep("build"), agentStep("plan"), agentStep("ship")},
	}
	replaced := decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+created.Id.String(), replace), http.StatusOK)
	if replaced.Version != 2 || replaced.Name != "flow2" || len(replaced.Steps) != 3 || replaced.Steps[0].Key != "build" {
		t.Errorf("replaced = %+v", replaced)
	}
}

func TestWorkflowValidationThroughTheAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	post := func(steps ...map[string]any) gen.Problem {
		t.Helper()
		return expectProblem(t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "w", "steps": steps}), http.StatusBadRequest, gen.ValidationFailed)
	}
	t.Run("unknown provider account names the account", func(t *testing.T) {
		p := post(choiceStep("a", map[string]any{"provider": "claude", "account": "missing"}))
		expectField(t, p, "steps[0].agent.run.account", gen.UnknownProviderAccount)
		if (*p.Errors)[0].Detail == nil || *(*p.Errors)[0].Detail != "missing" {
			t.Errorf("detail = %v", (*p.Errors)[0].Detail)
		}
	})
	t.Run("duplicate key", func(t *testing.T) {
		expectField(t, post(agentStep("a"), agentStep("a")), "steps[1].key", gen.NotUnique)
	})
	t.Run("reserved key", func(t *testing.T) {
		expectField(t, post(agentStep("done")), "steps[0].key", gen.ReservedKey)
	})
	t.Run("unknown outcome target", func(t *testing.T) {
		s := agentStep("a")
		s["outcomes"] = []map[string]any{{"key": "ok", "to": "nowhere"}}
		expectField(t, post(s), "steps[0].outcomes[0].to", gen.UnknownStep)
	})
	t.Run("schema error is reported with its path", func(t *testing.T) {
		s := agentStep("a")
		s["name"] = ""
		expectField(t, post(s), "steps[0].name", gen.TooShort)
	})
	t.Run("not found and bad id", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodGet, "/workflows/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodGet, "/workflows/nope", nil), http.StatusBadRequest, gen.ValidationFailed)
	})
}

func TestWorkflowWithACircleIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.workflow("flow", "plan")
	steps := []map[string]any{
		{"key": "a", "name": "A", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "b"}}},
		{"key": "b", "name": "B", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "a"}}},
	}
	yaml := "name: x\nsteps:\n" +
		"  - {key: a, name: A, type: queue, outcomes: [{key: go, to: b}]}\n" +
		"  - {key: b, name: B, type: queue, outcomes: [{key: go, to: a}]}\n"

	for name, rec := range map[string]func() *httptest.ResponseRecorder{
		"create": func() *httptest.ResponseRecorder {
			return e.do(http.MethodPost, "/workflows", map[string]any{"name": "w", "steps": steps})
		},
		"replace": func() *httptest.ResponseRecorder {
			return e.do(http.MethodPut, "/workflows/"+w.Id.String(), map[string]any{"name": "flow", "version": w.Version, "steps": steps})
		},
		"import": func() *httptest.ResponseRecorder { return e.do(http.MethodPost, "/workflows/import", yaml) },
	} {
		t.Run(name, func(t *testing.T) {
			p := expectProblem(t, rec(), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, "steps[0].outcomes[0].to", gen.StepCycle)
		})
	}
}

func TestWorkflowReplaceConflict(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.workflow("flow", "plan", "build")

	body := func(version int, keys ...string) map[string]any {
		steps := []map[string]any{}
		for _, k := range keys {
			steps = append(steps, agentStep(k))
		}
		return map[string]any{"name": "flow", "version": version, "steps": steps}
	}

	t.Run("stale version", func(t *testing.T) {
		decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), body(1, "plan", "build")), http.StatusOK)
		expectProblem(t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), body(1, "plan", "build")), http.StatusConflict, gen.Conflict)
	})
	t.Run("not found", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPut, "/workflows/"+uuid.NewString(), body(1, "plan")), http.StatusNotFound, gen.NotFound)
	})
	t.Run("invalid steps do not change the workflow", func(t *testing.T) {
		before := decode[gen.Workflow](t, e.do(http.MethodGet, "/workflows/"+w.Id.String(), nil), http.StatusOK)
		bad := body(before.Version, "plan")
		bad["steps"] = []map[string]any{choiceStep("plan", map[string]any{"provider": "claude", "account": "missing"})}
		expectProblem(t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), bad), http.StatusBadRequest, gen.ValidationFailed)
		after := decode[gen.Workflow](t, e.do(http.MethodGet, "/workflows/"+w.Id.String(), nil), http.StatusOK)
		if after.Version != before.Version {
			t.Errorf("version moved from %d to %d", before.Version, after.Version)
		}
	})
	t.Run("the outcome blocked is reserved", func(t *testing.T) {
		s := agentStep("a")
		s["outcomes"] = []map[string]any{{"key": "blocked", "to": "next"}}
		p := expectProblem(t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "x", "steps": []map[string]any{s}}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].outcomes[0].key", gen.ReservedKey)
	})
}

func TestWorkflowExportAndImport(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// A workflow with every step type, a multi-line prompt and a skip flag.
	steps := []map[string]any{
		{
			"key": "triage", "name": "Triage", "type": "agent", "skip_for_user_tasks": true,
			"agent":    map[string]any{"run": map[string]any{"provider": "claude", "model": "sonnet"}, "fallbacks": []map[string]any{{"provider": "codex"}}, "result_schema": "judgment", "instruction": "Line one.\nLine two.\n"},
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
	if !strings.HasPrefix(yaml, "name: Export me\nrules: |") || !strings.Contains(yaml, "instruction: |") {
		t.Errorf("export is not readable:\n%s", yaml)
	}
	if strings.Index(yaml, "key: triage") > strings.Index(yaml, "name: Triage") {
		t.Errorf("key does not come first:\n%s", yaml)
	}

	imported := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows/import", yaml), http.StatusCreated)
	if imported.Id == original.Id || imported.Name != original.Name {
		t.Fatalf("imported = %+v", imported)
	}
	if diff := cmp.Diff(original.Steps, imported.Steps); diff != "" {
		t.Errorf("the imported steps differ from the exported ones (-original +imported):\n%s", diff)
	}
	if got := imported.Steps[0].Agent; got.Instruction != "Line one.\nLine two.\n" || *got.ResultSchema != gen.Judgment {
		t.Errorf("agent = %+v", got)
	}
	if imported.Rules != original.Rules || original.Rules == "" {
		t.Errorf("rules = %q, want %q", imported.Rules, original.Rules)
	}

	expectProblem(t, e.do(http.MethodGet, "/workflows/"+uuid.NewString()+"/export", nil), http.StatusNotFound, gen.NotFound)
}

func TestWorkflowImportErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	tests := []struct {
		name  string
		yaml  string
		field string
		code  gen.FieldErrorCode
	}{
		{"not yaml", "name: [unclosed", "body", gen.InvalidFormat},
		{"not a mapping", "- just\n- a list\n", "body", gen.InvalidFormat},
		{"missing steps", "name: x\n", "steps", gen.Required},
		{"unknown field", "name: x\nbogus: 1\nsteps:\n  - key: a\n    name: A\n    type: queue\n    outcomes:\n      - key: ok\n        to: next\n", "bogus", gen.InvalidFormat},
		{"unknown account", "name: x\nsteps:\n  - key: a\n    name: A\n    type: agent\n    agent:\n      run:\n        provider: claude\n        account: nope\n      instruction: p\n    outcomes:\n      - key: ok\n        to: next\n", "steps[0].agent.run.account", gen.UnknownProviderAccount},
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

func TestWorkflowImportRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	step := "  - key: a\n    name: A\n    type: queue\n    outcomes:\n      - key: ok\n        to: next\n"

	t.Run("a second document", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/workflows/import", "name: x\nsteps:\n"+step+"---\nname: y\n"), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "body", gen.InvalidFormat)
	})
	t.Run("an alias", func(t *testing.T) {
		doc := "name: x\nsteps:\n  - &s\n    key: a\n    name: A\n    type: queue\n    outcomes:\n      - key: ok\n        to: next\n  - <<: *s\n    key: b\n"
		p := expectProblem(t, e.do(http.MethodPost, "/workflows/import", doc), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "body", gen.InvalidFormat)
	})
	t.Run("an expansion bomb of aliases", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("a: &a [x, x, x, x, x, x, x, x, x]\n")
		prev := "a"
		for i := 0; i < 9; i++ {
			name := string(rune('b' + i))
			b.WriteString(name + ": &" + name + " [*" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + "]\n")
			prev = name
		}
		expectProblem(t, e.do(http.MethodPost, "/workflows/import", b.String()), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("an unknown field is named", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/workflows/import", "name: x\nbogus: 1\nsteps:\n"+step), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "bogus", gen.InvalidFormat)
	})
	t.Run("the size limit", func(t *testing.T) {
		big := "name: x\n# " + strings.Repeat("a", 262144) + "\nsteps:\n" + step
		p := expectProblem(t, e.do(http.MethodPost, "/workflows/import", big), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "body", gen.TooLong)
	})
}

func TestUnknownFieldsAreRefusedInJSON(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	body := map[string]any{"name": "typo", "steps": []map[string]any{agentStep("a")}, "unknown_field": "x"}
	p := expectProblem(t, e.do(http.MethodPost, "/workflows", body), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "unknown_field", gen.InvalidFormat)

	// Nested objects too.
	p = expectProblem(t, e.do(http.MethodPut, "/settings", settingsWith(map[string]any{"tool": nil, "prompt": nil, "skill": nil, "extra": nil})), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "suggestion_projects.extra", gen.InvalidFormat)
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
	for _, n := range []string{"e", "b", "d", "a", "c"} {
		e.workflow(n, "s")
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

func TestListSkipsAnUnreadableWorkflow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.workflow("good", "a")
	// A document that passes the database checks but not the structure rules.
	e.exec(`WITH w AS (INSERT INTO workflows (name) VALUES ('damaged') RETURNING id),
		r AS (INSERT INTO workflow_revisions (workflow_id, number, document)
			SELECT id, 1, '{"shape":3,"steps":[{"key":"a","name":"A","type":"queue","outcomes":[{"key":"go","to":"ghost"}]}]}' FROM w RETURNING id, workflow_id)
		SELECT 1 FROM r`)
	e.exec(`UPDATE workflows w SET revision_id = r.id FROM workflow_revisions r WHERE r.workflow_id = w.id AND w.name = 'damaged'`)
	e.workflow("later", "a")

	list := decode[gen.WorkflowList](t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK)
	var names []string
	for _, w := range list.Items {
		names = append(names, w.Name)
	}
	if !slices.Equal(names, []string{"good", "later"}) {
		t.Errorf("names = %v", names)
	}
	if !strings.Contains(e.logs.String(), "skip an unreadable workflow") {
		t.Error("the skipped workflow is not logged")
	}
}

func TestStepLimitsSurviveAnOlderClient(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.workflow("limits", "build")
	put := func(fields map[string]any) {
		t.Helper()
		step := agentStep("build")
		a := step["agent"].(map[string]any)
		for k, v := range fields {
			a[k] = v
		}
		w = decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), map[string]any{"name": w.Name, "version": w.Version, "steps": []map[string]any{step}}), http.StatusOK)
	}
	put(map[string]any{"command_output_chars": 4000, "task_limit_tokens": 0})
	revision := w.Revision
	put(nil)
	if a := w.Steps[0].Agent; string(a.CommandOutputChars) != "4000" || string(a.TaskLimitTokens) != "0" {
		t.Fatalf("omitted fields lost: %+v", a)
	}
	put(map[string]any{"command_output_chars": nil})
	if a := w.Steps[0].Agent; a.CommandOutputChars != nil || string(a.TaskLimitTokens) != "0" || w.Revision != revision {
		t.Fatalf("reset changed other settings: %+v", a)
	}
}
