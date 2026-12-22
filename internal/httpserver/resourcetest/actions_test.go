// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func (e *env) copyOf(id uuid.UUID, body any) gen.Workflow {
	e.t.Helper()
	return decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows/"+id.String()+"/copy", body), http.StatusCreated)
}

func (e *env) comparison(id uuid.UUID) gen.WorkflowComparison {
	e.t.Helper()
	return decode[gen.WorkflowComparison](e.t, e.do(http.MethodGet, "/workflows/"+id.String()+"/compare", nil), http.StatusOK)
}

func sections(c gen.WorkflowComparison) []string {
	out := []string{}
	for _, s := range c.Sections {
		name := string(s.Kind)
		if s.Key != nil {
			name += " " + *s.Key
		}
		out = append(out, name)
	}
	return out
}

func TestACopyKeepsItsOriginAndComparesWithIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	builtin := e.builtins()[workflow.DefaultWorkflowName]
	limit := 1800
	e.put(builtin.Id, func(b *gen.WorkflowReplace) {
		b.Steps[0].Agent.TimeoutSeconds = &limit
		b.Steps[0].Agent.Run = &gen.RunChoice{Provider: gen.Codex}
	})

	first := e.copyOf(builtin.Id, nil)
	if first.Name != "Default (own)" || first.BuiltIn || first.Version != 1 || first.Revision != 1 || first.Origin == nil ||
		first.Origin.WorkflowId != builtin.Id || first.Origin.Revision != 1 || first.Rules != builtin.Rules {
		t.Fatalf("copy = %+v", first)
	}
	if a := first.Steps[0].Agent; a.Run == nil || a.Run.Provider != gen.Codex || *a.TimeoutSeconds != limit {
		t.Errorf("run settings of the copy = %+v", a)
	}
	// Run settings and the name are no difference.
	if got := sections(e.comparison(first.Id)); len(got) != 0 {
		t.Errorf("a fresh copy differs in %v", got)
	}
	second := e.copyOf(first.Id, map[string]any{"name": "Second"})
	if second.Name != "Second" || second.Origin == nil || *second.Origin != *first.Origin {
		t.Errorf("copy of a copy = %+v", second)
	}

	review := slices.IndexFunc(first.Steps, func(s gen.Step) bool { return s.Key == "review" })
	e.put(second.Id, func(b *gen.WorkflowReplace) { b.Steps[review].Agent.Instruction = "Read it twice." })
	got := e.comparison(second.Id)
	if !slices.Equal(sections(got), []string{"step review"}) {
		t.Fatalf("sections = %v", sections(got))
	}
	if !slices.ContainsFunc(got.Sections[0].Lines, func(l gen.WorkflowDiffLine) bool {
		return l.Kind == gen.WorkflowDiffAdded && strings.Contains(l.Text, "Read it twice.")
	}) {
		t.Errorf("lines = %+v", got.Sections[0].Lines)
	}

	// A release with a new text: the copy compares with the current one.
	e.editRevision(builtin.Id, `jsonb_set(document, '{rules}', '"Newer rules."')`)
	if got := sections(e.comparison(first.Id)); !slices.Equal(got, []string{"rules"}) {
		t.Errorf("sections after a release = %v", got)
	}

	own := e.workflow("plain", "a")
	if own.Origin != nil {
		t.Errorf("origin = %+v", own.Origin)
	}
	expect(t, e.do(http.MethodGet, "/workflows/"+own.Id.String()+"/compare", nil), http.StatusNotFound)
}

func TestDeleteAWorkflow(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	builtin := e.builtins()[workflow.DefaultWorkflowName]
	w, project := e.twoSteps()
	task, start := e.running(project.Id)
	path := "/workflows/" + w.Id.String()

	refused := func(status int, want ...string) {
		t.Helper()
		body := expect(t, e.do(http.MethodDelete, path, nil), status)
		for _, text := range want {
			if !strings.Contains(body, text) {
				t.Errorf("answer %s lacks %q", body, text)
			}
		}
	}
	if body := expect(t, e.do(http.MethodDelete, "/workflows/"+builtin.Id.String(), nil), http.StatusConflict); !strings.Contains(body, "built_in_workflow") {
		t.Errorf("built-in: %s", body)
	}
	number := "#" + strconv.Itoa(task.Number)
	refused(http.StatusConflict, "the project shop", "the task "+number)

	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"workflow_id": builtin.Id}), http.StatusOK)
	refused(http.StatusConflict, "the task "+number)

	e.exec("UPDATE runs SET state = 'stopped', ended_at = now() WHERE id = $1", start.RunID)
	e.exec("UPDATE tasks SET state = 'done', step_key = NULL, step_status = NULL, current_run_id = NULL WHERE id = $1", task.Id)
	expect(t, e.do(http.MethodDelete, path, nil), http.StatusNoContent)

	if _, listed := e.workflows()["flow"]; listed {
		t.Error("the workflow is still listed")
	}
	expect(t, e.do(http.MethodGet, path, nil), http.StatusNotFound)
	expect(t, e.do(http.MethodDelete, path, nil), http.StatusNotFound)
	expect(t, e.do(http.MethodPost, path+"/copy", nil), http.StatusNotFound)
	if body := expect(t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"workflow_id": w.Id}), http.StatusBadRequest); !strings.Contains(body, "unknown_workflow") {
		t.Errorf("switch to a deleted workflow: %s", body)
	}

	// The finished task still shows its steps.
	got := e.getTask(task.Id)
	if got.WorkflowId != w.Id || got.WorkflowRevision != 1 {
		t.Fatalf("task = %+v", got)
	}
	revision := decode[gen.WorkflowRevision](t, e.do(http.MethodGet, path+"/revisions/1", nil), http.StatusOK)
	if revision.Name != "flow" || len(revision.Steps) != 2 {
		t.Errorf("revision = %+v", revision)
	}
	expect(t, e.do(http.MethodGet, path+"/revisions/2", nil), http.StatusNotFound)
}

func TestOnlyRunSettingsThatATaskCanUseKeepAnAccount(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	e.exec("INSERT INTO provider_accounts (name, family) VALUES ('spare', 'anthropic'), ('held', 'anthropic')")
	choose := func(name, account string) gen.Workflow {
		w := e.workflow(name, "build")
		return e.put(w.Id, func(b *gen.WorkflowReplace) {
			b.Steps[0].Agent.Run = &gen.RunChoice{Provider: gen.Claude, Account: &account}
		})
	}

	deleted := choose("deleted", "spare")
	expect(t, e.do(http.MethodDelete, "/provider-accounts/spare", nil), http.StatusConflict)
	expect(t, e.do(http.MethodDelete, "/workflows/"+deleted.Id.String(), nil), http.StatusNoContent)
	expect(t, e.do(http.MethodDelete, "/provider-accounts/spare", nil), http.StatusNoContent)

	held := choose("held", "held")
	project := e.project("shop", held.Id)
	task := e.started(project.Id)
	e.exec("UPDATE tasks SET workflow_revision_id = (SELECT revision_id FROM workflows WHERE id = $1) WHERE id = $2", held.Id, task.Id)
	// The newest revision loses the step, the open task still walks it.
	e.put(held.Id, func(b *gen.WorkflowReplace) {
		b.Steps[0].Key, b.Steps[0].Name = "other", "Other"
		b.Steps[0].Agent.Run = nil
	})
	if body := expect(t, e.do(http.MethodDelete, "/provider-accounts/held", nil), http.StatusConflict); !strings.Contains(body, "the workflow held") {
		t.Errorf("answer = %s", body)
	}
}

// expect checks the status of an answer and returns its body.
func expect(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	return rec.Body.String()
}
