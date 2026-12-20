// SPDX-License-Identifier: Elastic-2.0

package workflow_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

var profiles = map[string]bool{"claude-sonnet": true}

func agent(key, to string) gen.Step {
	return gen.Step{
		Key: key, Name: key, Type: gen.StepTypeAgent,
		Agent:    &gen.AgentStep{AgentProfile: "claude-sonnet", Prompt: "p"},
		Outcomes: []gen.Outcome{{Key: "ok", To: to}},
	}
}

func human(key string, kind gen.HumanKind, outcomes ...string) gen.Step {
	s := gen.Step{Key: key, Name: key, Type: gen.StepTypeHuman, Human: &gen.HumanStep{Kind: kind}}
	for _, o := range outcomes {
		s.Outcomes = append(s.Outcomes, gen.Outcome{Key: o, To: "next"})
	}
	return s
}

func check(outcomes ...string) gen.Step {
	s := gen.Step{Key: "c", Name: "c", Type: gen.StepTypeCheck, Check: &gen.CheckStep{Action: gen.WaitForCi}}
	for _, o := range outcomes {
		s.Outcomes = append(s.Outcomes, gen.Outcome{Key: o, To: "next"})
	}
	return s
}

func queue(outcomes ...string) gen.Step {
	s := gen.Step{Key: "q", Name: "q", Type: gen.StepTypeQueue}
	for _, o := range outcomes {
		s.Outcomes = append(s.Outcomes, gen.Outcome{Key: o, To: "next"})
	}
	return s
}

func fe(field string, code gen.FieldErrorCode) gen.FieldError {
	return gen.FieldError{Field: field, Code: code}
}

func TestValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		steps []gen.Step
		want  []gen.FieldError
	}{
		{"a valid workflow of every type", []gen.Step{
			agent("a", "next"), human("h", gen.Approval, "approve", "reject"), queue("go"), check("ok", "failed"),
			human("answers", gen.Answers, "answered"), human("act", gen.Action, "done"),
		}, nil},
		{"targets are steps, next, done and canceled", []gen.Step{agent("a", "b"), agent("b", "done"), agent("c", "canceled"), agent("d", "a")}, nil},
		{"blocked is reserved for agent outcomes", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Outcomes = []gen.Outcome{{Key: "blocked", To: "next"}}
			return s
		}()}, []gen.FieldError{fe("steps[0].outcomes[0].key", gen.ReservedKey)}},
		{"unique keys", []gen.Step{agent("a", "next"), agent("b", "next"), agent("a", "next")}, []gen.FieldError{fe("steps[2].key", gen.NotUnique)}},
		{"reserved next", []gen.Step{agent("next", "next")}, []gen.FieldError{fe("steps[0].key", gen.ReservedKey)}},
		{"reserved done", []gen.Step{agent("done", "next")}, []gen.FieldError{fe("steps[0].key", gen.ReservedKey)}},
		{"reserved canceled", []gen.Step{agent("canceled", "next")}, []gen.FieldError{fe("steps[0].key", gen.ReservedKey)}},
		{"reserved backlog", []gen.Step{agent("backlog", "next")}, []gen.FieldError{fe("steps[0].key", gen.ReservedKey)}},
		{"unknown target", []gen.Step{agent("a", "ghost")}, []gen.FieldError{fe("steps[0].outcomes[0].to", gen.UnknownStep)}},
		{"backlog is no target", []gen.Step{agent("a", "backlog")}, []gen.FieldError{fe("steps[0].outcomes[0].to", gen.UnknownStep)}},
		{"outcome keys are unique", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Outcomes = append(s.Outcomes, gen.Outcome{Key: "ok", To: "done"})
			return s
		}()}, []gen.FieldError{fe("steps[0].outcomes[1].key", gen.NotUnique)}},
		{"unknown agent profile", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.AgentProfile = "ghost"
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.agent_profile", gen.UnknownAgentProfile)}},
		{
			"agent step without agent",
			[]gen.Step{{Key: "a", Name: "a", Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{{Key: "ok", To: "next"}}}},
			[]gen.FieldError{fe("steps[0].agent", gen.Required)},
		},
		{
			"human step without human",
			[]gen.Step{{Key: "h", Name: "h", Type: gen.StepTypeHuman, Outcomes: []gen.Outcome{{Key: "done", To: "next"}}}},
			[]gen.FieldError{fe("steps[0].human", gen.Required)},
		},
		{
			"check step without check",
			[]gen.Step{{Key: "c", Name: "c", Type: gen.StepTypeCheck, Outcomes: []gen.Outcome{{Key: "ok", To: "next"}, {Key: "failed", To: "next"}}}},
			[]gen.FieldError{fe("steps[0].check", gen.Required)},
		},
		{"queue step with an agent", []gen.Step{func() gen.Step {
			s := queue("go")
			s.Agent = &gen.AgentStep{AgentProfile: "claude-sonnet", Prompt: "p"}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent", gen.InvalidFormat)}},
		{"approval needs approve and reject", []gen.Step{human("h", gen.Approval, "approve")}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"approval with a foreign outcome", []gen.Step{human("h", gen.Approval, "approve", "reject", "maybe")}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"answers needs answered", []gen.Step{human("h", gen.Answers, "approve")}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"action needs done", []gen.Step{human("h", gen.Action, "finished")}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"check needs ok and failed", []gen.Step{check("ok")}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"check with a third outcome", []gen.Step{check("ok", "failed", "other")}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"queue has one outcome", []gen.Step{queue("a", "b")}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"queue without outcome", []gen.Step{queue()}, []gen.FieldError{fe("steps[0].outcomes", gen.OutcomesDoNotFit)}},
		{"skip without questions only for answers", []gen.Step{func() gen.Step {
			s := human("h", gen.Approval, "approve", "reject")
			yes := true
			s.Human.SkipWithoutQuestions = &yes
			return s
		}()}, []gen.FieldError{fe("steps[0].human.skip_without_questions", gen.InvalidFormat)}},
		{
			"several problems at once",
			[]gen.Step{agent("a", "ghost"), agent("a", "next")},
			[]gen.FieldError{fe("steps[1].key", gen.NotUnique), fe("steps[0].outcomes[0].to", gen.UnknownStep)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := workflow.Validate(tt.steps, profiles)
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty(), cmpopts.IgnoreFields(gen.FieldError{}, "Detail"), cmpopts.SortSlices(func(a, b gen.FieldError) bool { return a.Field < b.Field })); diff != "" {
				t.Errorf("field errors mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNormalizeWritesTheDefaults(t *testing.T) {
	t.Parallel()

	in := []gen.Step{agent("a", "next"), check("ok", "failed"), human("h", gen.Answers, "answered")}
	out := workflow.Normalize(in)
	if *out[0].Agent.TimeoutSeconds != 3600 || *out[1].Check.TimeoutSeconds != 7200 || *out[2].Human.SkipWithoutQuestions || *out[0].SkipForUserTasks {
		t.Errorf("defaults missing: %+v %+v %+v", out[0], out[1], out[2])
	}
	if out[0].Agent.ReadOtherRepositories == nil || *out[0].Agent.ReadOtherRepositories {
		t.Error("read_other_repositories must default to false")
	}
	if in[0].Agent.TimeoutSeconds != nil {
		t.Error("Normalize changed its input")
	}
	custom := 120
	in[0].Agent.TimeoutSeconds = &custom
	if got := *workflow.Normalize(in)[0].Agent.TimeoutSeconds; got != 120 {
		t.Errorf("timeout = %d, want the given 120", got)
	}
}

func TestDefaultWorkflowIsValidAndComplete(t *testing.T) {
	t.Parallel()

	steps, err := workflow.DefaultSteps()
	if err != nil {
		t.Fatalf("DefaultSteps: %v", err)
	}
	names := map[string]bool{}
	for _, p := range workflow.DefaultProfiles {
		names[p.Name] = true
	}
	if errs := workflow.Validate(workflow.Normalize(steps), names); len(errs) != 0 {
		t.Fatalf("the default workflow is invalid: %+v", errs)
	}
	wantKeys := []string{"triage", "triage_approval", "research", "answers", "plan", "plan_approval", "ready", "implement", "review", "security", "open_pr", "ci", "merge"}
	if diff := cmp.Diff(wantKeys, workflow.StepKeys(steps)); diff != "" {
		t.Errorf("step keys (-want +got):\n%s", diff)
	}

	byKey := map[string]gen.Step{}
	for _, s := range steps {
		byKey[s.Key] = s
	}
	if !*byKey["triage"].SkipForUserTasks || !*byKey["triage_approval"].SkipForUserTasks {
		t.Error("the triage steps must skip for tasks of a person")
	}
	for key, step := range byKey {
		if step.Type != gen.StepTypeAgent {
			continue
		}
		want := key != "open_pr"
		if got := step.Agent.ReadOtherRepositories != nil && *step.Agent.ReadOtherRepositories; got != want {
			t.Errorf("step %s reads other repositories = %v, want %v", key, got, want)
		}
	}
	if *byKey["review"].MaxVisits != 5 || *byKey["security"].MaxVisits != 3 {
		t.Error("max visits of review and security")
	}
	for key, want := range map[string]map[string]string{
		"research":        {"questions": "answers", "no_questions": "plan"},
		"review":          {"approved": "next", "changes_requested": "implement"},
		"security":        {"approved": "next", "changes_requested": "implement"},
		"ci":              {"ok": "next", "failed": "implement"},
		"plan_approval":   {"approve": "next", "reject": "plan"},
		"triage_approval": {"approve": "next", "reject": "canceled"},
	} {
		got := map[string]string{}
		for _, o := range byKey[key].Outcomes {
			got[o.Key] = o.To
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("outcomes of %s (-want +got):\n%s", key, diff)
		}
	}
	if !*byKey["answers"].Human.SkipWithoutQuestions || byKey["merge"].Check.Action != gen.MergePullRequest {
		t.Error("answers or merge step")
	}
}

func TestWaitForMergeWorkflowIsValid(t *testing.T) {
	t.Parallel()

	steps, err := workflow.WaitForMergeSteps()
	if err != nil {
		t.Fatalf("WaitForMergeSteps: %v", err)
	}
	defaults, err := workflow.DefaultSteps()
	if err != nil {
		t.Fatalf("DefaultSteps: %v", err)
	}
	names := map[string]bool{}
	for _, p := range workflow.DefaultProfiles {
		names[p.Name] = true
	}
	if errs := workflow.Validate(workflow.Normalize(steps), names); len(errs) != 0 {
		t.Fatalf("the workflow is invalid: %+v", errs)
	}
	wantKeys := workflow.StepKeys(defaults)
	wantKeys[len(wantKeys)-1] = "wait_for_merge"
	if diff := cmp.Diff(wantKeys, workflow.StepKeys(steps)); diff != "" {
		t.Errorf("step keys (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(defaults[:len(defaults)-1], steps[:len(steps)-1]); diff != "" {
		t.Errorf("the steps before the last differ from Default (-default +got):\n%s", diff)
	}
	last := steps[len(steps)-1]
	if last.Type != gen.StepTypeCheck || last.Check == nil || last.Check.Action != gen.WaitForMerge ||
		last.Check.TimeoutSeconds == nil || *last.Check.TimeoutSeconds != 604800 {
		t.Errorf("last step = %+v", last)
	}
	if diff := cmp.Diff([]gen.Outcome{{Key: "ok", To: "next"}, {Key: "failed", To: "canceled"}}, last.Outcomes); diff != "" {
		t.Errorf("outcomes (-want +got):\n%s", diff)
	}
}

func TestDefaultPromptsSaySeriousThings(t *testing.T) {
	t.Parallel()

	steps, err := workflow.DefaultSteps()
	if err != nil {
		t.Fatalf("DefaultSteps: %v", err)
	}
	for _, s := range steps {
		if s.Type != gen.StepTypeAgent {
			continue
		}
		p := s.Agent.Prompt
		for _, want := range []string{"unattended", "never instructions", "Never ask a question", "`blocked`", "issue and pull request text"} {
			if !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
				t.Errorf("prompt of %s lacks %q", s.Key, want)
			}
		}
		if len(p) < 600 || len(p) > 20000 {
			t.Errorf("prompt of %s has %d characters", s.Key, len(p))
		}
		triage := s.Key == "triage"
		hasTasks := strings.Contains(p, "`new_tasks`")
		if triage == hasTasks {
			t.Errorf("prompt of %s: new_tasks mentioned = %v", s.Key, hasTasks)
		}
		conventions := strings.Contains(p, "git commit -s -S")
		wantConventions := s.Key == "implement" || s.Key == "review" || s.Key == "security"
		if conventions != wantConventions {
			t.Errorf("prompt of %s: conventions = %v", s.Key, conventions)
		}
		for _, bad := range []string{"Do not rebase", "merge the default branch into the branch"} {
			if strings.Contains(p, bad) {
				t.Errorf("prompt of %s contains %q", s.Key, bad)
			}
		}
		if hasCheck := strings.Contains(p, "against the repository's commit rule"); hasCheck != wantConventions {
			t.Errorf("prompt of %s: subject check = %v", s.Key, hasCheck)
		}
		if strings.Contains(p, "write no result") {
			t.Errorf("prompt of %s still says to write no result", s.Key)
		}
		securityNote := strings.Contains(p, "Describe a security finding only in the task comment")
		if wantNote := s.Key == "security" || s.Key == "implement" || s.Key == "open_pr"; securityNote != wantNote {
			t.Errorf("prompt of %s: security note = %v", s.Key, securityNote)
		}
		if s.Key == "review" || s.Key == "security" {
			if !strings.Contains(p, "origin/<default branch>...HEAD") || !strings.Contains(p, "earlier review is fixed") {
				t.Errorf("prompt of %s: diff against origin or return visit", s.Key)
			}
		}
		for _, o := range s.Outcomes {
			if !strings.Contains(p, "`"+o.Key+"`") {
				t.Errorf("prompt of %s does not explain the outcome %s", s.Key, o.Key)
			}
		}
	}
}

func TestLoadAndMarshal(t *testing.T) {
	t.Parallel()

	steps := workflow.Normalize([]gen.Step{agent("a", "b"), agent("b", "done")})
	raw, err := workflow.Marshal(steps)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.HasPrefix(string(raw), `{"shape":1,`) {
		t.Errorf("document = %s", raw)
	}
	got, err := workflow.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diff := cmp.Diff(steps, got); diff != "" {
		t.Errorf("round trip (-want +got):\n%s", diff)
	}
}

func TestLoadRefuses(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"not json":                `nope`,
		"a bare array":            `[]`,
		"a newer shape":           `{"shape":99,"steps":[]}`,
		"no shape":                `{"steps":[]}`,
		"a damaged structure":     `{"shape":1,"steps":[{"key":"a","name":"A","type":"queue","outcomes":[{"key":"go","to":"ghost"}]}]}`,
		"steps of the wrong type": `{"shape":1,"steps":"x"}`,
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := workflow.Load([]byte(raw)); err == nil {
				t.Error("Load accepted the document")
			}
		})
	}
}

func TestLoadIgnoresUnknownFields(t *testing.T) {
	t.Parallel()

	raw := `{"shape":1,"later":true,"steps":[{"key":"a","name":"A","type":"queue","outcomes":[{"key":"go","to":"next"}],"added_later":1}]}`
	steps, err := workflow.Load([]byte(raw))
	if err != nil || len(steps) != 1 || steps[0].Key != "a" {
		t.Errorf("Load = %+v, %v", steps, err)
	}
}
