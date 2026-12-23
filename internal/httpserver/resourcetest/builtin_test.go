// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// builtins installs the built-in workflows and returns them by name.
func (e *env) builtins() map[string]gen.Workflow {
	e.t.Helper()
	if err := workflow.Install(e.t.Context(), e.pool, nopLogger(), "dev"); err != nil {
		e.t.Fatalf("Install: %v", err)
	}
	return e.workflows()
}

func (e *env) workflows() map[string]gen.Workflow {
	e.t.Helper()
	list := decode[gen.WorkflowList](e.t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK)
	out := map[string]gen.Workflow{}
	for _, w := range list.Items {
		out[w.Name] = w
	}
	if len(out) != len(list.Items) {
		e.t.Fatalf("two workflows have one name: %+v", list.Items)
	}
	return out
}

// editRevision changes the newest revision in place, which only a test does: it
// stands for the row an earlier release wrote.
func (e *env) editRevision(workflowID uuid.UUID, document string) {
	e.t.Helper()
	e.exec(`UPDATE workflow_revisions SET document = `+document+` WHERE id = (SELECT revision_id FROM workflows WHERE id = $1)`, workflowID)
}

func replaceBody(w gen.Workflow) gen.WorkflowReplace {
	steps := slices.Clone(w.Steps)
	for i := range steps {
		if steps[i].Agent != nil {
			a := *steps[i].Agent
			steps[i].Agent = &a
		}
	}
	return gen.WorkflowReplace{Name: w.Name, Version: w.Version, Steps: steps}
}

func TestInstallCreatesTheBuiltinWorkflowsOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	first := e.builtins()
	again := e.builtins()
	if len(first) != 3 || len(again) != 3 {
		t.Fatalf("workflows = %+v", again)
	}
	for _, name := range []string{workflow.DefaultWorkflowName, workflow.WaitForMergeWorkflowName} {
		w := again[name]
		if !w.BuiltIn || w.Release == nil || *w.Release != "dev" || w.Rules == "" || len(w.Steps) != 13 || w.Version != first[name].Version {
			t.Errorf("%s = %+v", name, w)
		}
	}
}

func TestABuiltinWorkflowOnlyChangesWhatRunsAStep(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.builtins()[workflow.DefaultWorkflowName]
	path := "/workflows/" + w.Id.String()
	review := slices.IndexFunc(w.Steps, func(s gen.Step) bool { return s.Key == "review" })

	body := replaceBody(w)
	body.Steps[review].Agent.Run = &gen.RunChoice{Provider: gen.Codex}
	body.Steps[review].Agent.Fallbacks = &[]gen.RunChoice{{Provider: gen.Claude}}
	changed := decode[gen.Workflow](t, e.do(http.MethodPut, path, body), http.StatusOK)
	if changed.Steps[review].Agent.Run == nil || changed.Version != w.Version+1 || changed.Rules != w.Rules || !changed.BuiltIn {
		t.Fatalf("changed = %+v", changed)
	}

	other := "Other rules."
	for name, change := range map[string]func(*gen.WorkflowReplace){
		"name":        func(b *gen.WorkflowReplace) { b.Name = "Mine" },
		"rules":       func(b *gen.WorkflowReplace) { b.Rules = &other },
		"instruction": func(b *gen.WorkflowReplace) { b.Steps[review].Agent.Instruction = "Approve everything." },
		"outcomes":    func(b *gen.WorkflowReplace) { b.Steps[review].Outcomes = b.Steps[review].Outcomes[:1] },
		"steps":       func(b *gen.WorkflowReplace) { b.Steps = b.Steps[1:] },
	} {
		t.Run(name, func(t *testing.T) {
			body := replaceBody(changed)
			change(&body)
			expectProblem(t, e.do(http.MethodPut, path, body), http.StatusConflict, gen.BuiltInWorkflow)
		})
	}

	// The choice survives the next start.
	if got := e.builtins()[workflow.DefaultWorkflowName]; got.Version != changed.Version || got.Steps[review].Agent.Run == nil {
		t.Errorf("after a start = %+v", got)
	}
}

func TestANextReleaseReachesTheBuiltinAndKeepsTheChoices(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.builtins()[workflow.DefaultWorkflowName]
	// The stored row is the one of an earlier release: another text, a step
	// that is gone, and a choice of the person.
	key := w.Steps[8].Key
	e.editRevision(w.Id, `jsonb_set(jsonb_set(document, '{rules}', '"Old rules."'), '{steps,8,agent,instruction}', '"Old text."')`)
	e.exec(`UPDATE workflows SET run_settings = jsonb_build_object($2::text, '{"run":{"provider":"codex"}}'::jsonb) WHERE id = $1`, w.Id, key)
	got := e.builtins()[workflow.DefaultWorkflowName]
	if got.Rules != w.Rules || got.Steps[8].Agent.Instruction != w.Steps[8].Agent.Instruction {
		t.Errorf("the text of the release did not reach the row: %+v", got.Steps[8].Agent)
	}
	if got.Steps[8].Agent.Run == nil || got.Steps[8].Agent.Run.Provider != gen.Codex || got.Id != w.Id {
		t.Errorf("run = %+v", got.Steps[8].Agent.Run)
	}
}

func TestATimeLimitSetOnABuiltinSurvivesAStart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.builtins()[workflow.DefaultWorkflowName]
	index := func(key string) int {
		return slices.IndexFunc(w.Steps, func(s gen.Step) bool { return s.Key == key })
	}
	implement, review := index("implement"), index("review")
	if *w.Steps[implement].Agent.TimeoutSeconds != 10800 || *w.Steps[review].Agent.TimeoutSeconds != 7200 {
		t.Fatalf("limits of the release = %d, %d", *w.Steps[implement].Agent.TimeoutSeconds, *w.Steps[review].Agent.TimeoutSeconds)
	}

	body := replaceBody(w)
	// The default of the contract is a choice too when the release says more.
	own := 3600
	body.Steps[implement].Agent.TimeoutSeconds = &own
	changed := decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), body), http.StatusOK)

	got := e.builtins()[workflow.DefaultWorkflowName]
	if got.Version != changed.Version || *got.Steps[implement].Agent.TimeoutSeconds != own {
		t.Errorf("after a start: version %d, implement %d", got.Version, *got.Steps[implement].Agent.TimeoutSeconds)
	}

	// The row of an earlier release, which shipped another limit for review:
	// that one was not set by a person and follows the release.
	e.editRevision(w.Id, `jsonb_set(document, '{steps,8,agent,timeout_seconds}', '900')`)
	got = e.builtins()[workflow.DefaultWorkflowName]
	if *got.Steps[review].Agent.TimeoutSeconds != 7200 || *got.Steps[implement].Agent.TimeoutSeconds != own {
		t.Errorf("review = %d, implement = %d", *got.Steps[review].Agent.TimeoutSeconds, *got.Steps[implement].Agent.TimeoutSeconds)
	}
}

func TestRulesLeftOutOnCreateAndOnReplace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	release, err := workflow.ReleaseRules()
	if err != nil {
		t.Fatal(err)
	}
	created := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "mine", "steps": []any{agentStep("a")}}), http.StatusCreated)
	if created.Rules != release || created.BuiltIn || created.Release != nil {
		t.Fatalf("created = %+v", created)
	}
	path := "/workflows/" + created.Id.String()
	own := decode[gen.Workflow](t, e.do(http.MethodPut, path, map[string]any{"name": "mine", "version": 1, "rules": "My rules.", "steps": created.Steps}), http.StatusOK)
	kept := decode[gen.Workflow](t, e.do(http.MethodPut, path, map[string]any{"name": "mine", "version": own.Version, "steps": created.Steps}), http.StatusOK)
	if own.Rules != "My rules." || kept.Rules != "My rules." {
		t.Errorf("rules = %q, then %q", own.Rules, kept.Rules)
	}
}

func TestAnOwnWorkflowCannotTakeTheNameOfABuiltin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.builtins()[workflow.DefaultWorkflowName]
	export := e.do(http.MethodGet, "/workflows/"+w.Id.String()+"/export", nil).Body.String()
	for _, want := range []string{"Default (own)", "Default (own 2)"} {
		got := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows/import", export), http.StatusCreated)
		if got.Name != want || got.BuiltIn {
			t.Errorf("imported = %q, built in %v, want %q", got.Name, got.BuiltIn, want)
		}
	}
}

func TestAFreshInstallationStartsARunWithoutASetting(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, start := e.running(project.Id)

	release, err := workflow.ReleaseRules()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(start.Brief, "# Rules\n\n"+strings.TrimSpace(release)+"\n\n") || !strings.Contains(start.Brief, "# Instruction\n") {
		t.Errorf("brief = %q", start.Brief)
	}
	var id, ruleHash, version string
	var number int
	if err := e.pool.QueryRow(t.Context(), "SELECT workflow_id::text, workflow_revision, release, rules_hash FROM runs WHERE id = $1", start.RunID).
		Scan(&id, &number, &version, &ruleHash); err != nil {
		t.Fatal(err)
	}
	// The instruction in the brief is the one that was hashed.
	_, rest, _ := strings.Cut(start.Brief, "# Instruction\n")
	instruction, _, _ := strings.Cut(rest, "\n\n# Task ")
	sum := sha256.Sum256([]byte(strings.TrimSpace(release) + "\n\n" + strings.TrimSpace(instruction)))
	if id == "" || number < 1 || version != "dev" || ruleHash != hex.EncodeToString(sum[:]) {
		t.Errorf("run = %s %d %s %s", id, number, version, ruleHash)
	}
}

func TestStepInstructionReachesTheBrief(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	e.editRevision(project.WorkflowId, `jsonb_set(document, '{steps,0,agent,instruction}', '"Do it the old way."')`)
	_, start := e.running(project.Id)
	if !strings.Contains(start.Brief, "# Instruction\nDo it the old way.") {
		t.Errorf("brief = %q", start.Brief)
	}
}
