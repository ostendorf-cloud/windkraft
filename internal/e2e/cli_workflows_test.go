// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func mustRun(t *testing.T, provider, model, thinking string) gen.RunChoice {
	t.Helper()
	r, err := windkraftcli.RunChoiceOf(provider, "", model, thinking)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func runText(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	r, err := windkraftcli.RunOf(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r == nil {
		return "none"
	}
	return windkraftcli.FormatRunChoice(*r)
}

// TestATokenChoosesWhatRunsAStep calls the server with an API token the way `windkraft workflows` and
// `windkraft providers default` do: it sets a run with a thinking level and two fallbacks on an agent step,
// reads them back, clears the run, and sets and clears default_run and initiative_run without touching
// the other choice or initiative_turns.
func TestATokenChoosesWhatRunsAStep(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx := t.Context()

	before, err := c.ResolveWorkflow(ctx, workflow.DefaultWorkflowName)
	if err != nil {
		t.Fatalf("ResolveWorkflow: %v", err)
	}
	var key string
	for _, s := range before.Steps {
		if s.Agent != nil && key == "" {
			key = s.Key
		}
	}
	if key == "" {
		t.Fatal("the default workflow has no agent step")
	}

	if !before.BuiltIn {
		t.Fatal("the default workflow is not built in: the test would not show that set-run works on one")
	}
	run := mustRun(t, "claude", "opus", "high")
	if _, err := c.SetStepRun(ctx, workflow.DefaultWorkflowName, key, &run); err != nil {
		t.Fatalf("SetStepRun: %v", err)
	}
	fallbacks := []gen.RunChoice{mustRun(t, "codex", "", ""), mustRun(t, "claude", "sonnet", "")}
	if _, err := c.SetStepFallbacks(ctx, before.Id.String(), key, fallbacks); err != nil {
		t.Fatalf("SetStepFallbacks: %v", err)
	}
	read, err := c.ResolveWorkflow(ctx, workflow.DefaultWorkflowName)
	if err != nil {
		t.Fatal(err)
	}
	var step gen.AgentStep
	for _, s := range read.Steps {
		if s.Key == key {
			step = *s.Agent
		}
	}
	if windkraftcli.FormatRunChoice(*step.Run) != "provider=claude,model=opus,thinking=high" || step.Fallbacks == nil || len(*step.Fallbacks) != 2 || (*step.Fallbacks)[0].Provider != gen.Codex {
		t.Fatalf("step after the change = %+v", step)
	}
	if read.Version != before.Version+2 || len(read.Steps) != len(before.Steps) {
		t.Errorf("version %d, %d steps, was %d, %d", read.Version, len(read.Steps), before.Version, len(before.Steps))
	}

	// A level the provider does not offer (opencode has none) comes back as its own error.
	bad := mustRun(t, "opencode", "", "high")
	_, err = c.SetStepRun(ctx, workflow.DefaultWorkflowName, key, &bad)
	var problem *windkraftcli.ProblemError
	if !errors.As(err, &problem) || len(problem.Fields) != 1 || problem.Fields[0].Code != gen.InvalidThinking {
		t.Errorf("a level the provider lacks: err = %v", err)
	}

	if _, err := c.ClearStepRun(ctx, workflow.DefaultWorkflowName, key); err != nil {
		t.Fatalf("ClearStepRun: %v", err)
	}
	read, err = c.ResolveWorkflow(ctx, workflow.DefaultWorkflowName)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range read.Steps {
		if s.Key == key && (s.Agent.Run != nil || s.Agent.Fallbacks == nil || len(*s.Agent.Fallbacks) != 2) {
			t.Errorf("after clear-run = %+v", s.Agent)
		}
	}

	// The defaults.
	start, err := c.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	def := mustRun(t, "claude", "", "high")
	got, err := c.SetRuns(ctx, windkraftcli.RunChange{Set: &def}, windkraftcli.RunChange{})
	if err != nil {
		t.Fatalf("SetRuns default: %v", err)
	}
	if runText(t, got.DefaultRun) != "provider=claude,thinking=high" || runText(t, got.InitiativeRun) != runText(t, start.InitiativeRun) {
		t.Errorf("after the default = %s, %s", got.DefaultRun, got.InitiativeRun)
	}
	ini := mustRun(t, "codex", "", "")
	got, err = c.SetRuns(ctx, windkraftcli.RunChange{}, windkraftcli.RunChange{Set: &ini})
	if err != nil {
		t.Fatalf("SetRuns initiative: %v", err)
	}
	if runText(t, got.DefaultRun) != "provider=claude,thinking=high" || runText(t, got.InitiativeRun) != "provider=codex" {
		t.Errorf("after the initiative run = %s, %s", got.DefaultRun, got.InitiativeRun)
	}
	got, err = c.SetRuns(ctx, windkraftcli.RunChange{Clear: true}, windkraftcli.RunChange{})
	if err != nil {
		t.Fatalf("SetRuns clear: %v", err)
	}
	if runText(t, got.DefaultRun) != "none" || runText(t, got.InitiativeRun) != "provider=codex" {
		t.Errorf("after clearing the default = %s, %s", got.DefaultRun, got.InitiativeRun)
	}
	got, err = c.SetRuns(ctx, windkraftcli.RunChange{}, windkraftcli.RunChange{Clear: true})
	if err != nil {
		t.Fatalf("SetRuns clear initiative: %v", err)
	}
	if runText(t, got.DefaultRun) != "none" || runText(t, got.InitiativeRun) != "none" {
		t.Errorf("after clearing both = %s, %s", got.DefaultRun, got.InitiativeRun)
	}

	// Nothing else changed.
	end, err := c.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if (start.InitiativeTurns == nil) != (end.InitiativeTurns == nil) || (start.InitiativeTurns != nil && *start.InitiativeTurns != *end.InitiativeTurns) {
		t.Errorf("initiative_turns = %v, was %v", end.InitiativeTurns, start.InitiativeTurns)
	}
	a, _ := json.Marshal([]any{start.SuggestionProjects, start.IndependentFamily, start.TaskLimits})
	b, _ := json.Marshal([]any{end.SuggestionProjects, end.IndependentFamily, end.TaskLimits})
	if string(a) != string(b) {
		t.Errorf("settings changed: %s, was %s", b, a)
	}
}

// TestATokenChangesAWorkflow copies a built-in workflow the way `windkraft workflows` does, exports it, saves
// a changed text, compares it and deletes it.
func TestATokenChangesAWorkflow(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx := t.Context()

	copied, err := c.CopyWorkflow(ctx, workflow.DefaultWorkflowName, "Mine")
	if err != nil {
		t.Fatalf("CopyWorkflow: %v", err)
	}
	data, err := c.ExportWorkflow(ctx, "Mine")
	if err != nil {
		t.Fatalf("ExportWorkflow: %v", err)
	}
	in, err := windkraftcli.ParseWorkflowYAML(data)
	if err != nil {
		t.Fatalf("parse the export: %v", err)
	}
	changed := strings.Replace(string(data), "name: Mine\n", "name: Mine too\n", 1)
	saved, err := c.ReplaceWorkflowYAML(ctx, "Mine", []byte(changed), 0)
	if err != nil {
		t.Fatalf("ReplaceWorkflowYAML: %v", err)
	}
	if saved.Name != "Mine too" || saved.Revision != copied.Revision || len(saved.Steps) != len(in.Steps) {
		t.Errorf("a new name: %q revision %d, %d steps", saved.Name, saved.Revision, len(saved.Steps))
	}
	rules := "Rules of my own."
	in.Name, in.Rules = "Mine too", &rules
	again, err := c.ReplaceWorkflow(ctx, saved.Id, gen.WorkflowReplace{Name: in.Name, Rules: in.Rules, Steps: in.Steps, Version: saved.Version})
	if err != nil || again.Revision != 2 {
		t.Fatalf("new rules: revision %d, %v", again.Revision, err)
	}
	got, err := c.CompareWorkflow(ctx, "Mine too")
	if err != nil || len(got.Sections) != 1 || got.Sections[0].Kind != gen.WorkflowDiffRules {
		t.Fatalf("CompareWorkflow = %+v, %v", got.Sections, err)
	}
	if _, err := c.ImportWorkflow(ctx, data); err != nil {
		t.Errorf("ImportWorkflow: %v", err)
	}
	if _, err := c.DeleteWorkflow(ctx, "Mine too"); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
}
