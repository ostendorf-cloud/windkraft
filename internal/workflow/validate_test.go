// SPDX-License-Identifier: Elastic-2.0

package workflow_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// accounts are the provider accounts of the tests with their family.
var accounts = map[string]string{"claude-a": "anthropic", "codex-a": "openai"}

func agent(key, to string) gen.Step {
	return gen.Step{
		Key: key, Name: key, Type: gen.StepTypeAgent,
		Agent:    &gen.AgentStep{Skills: &[]gen.SkillName{"windkraft-implement"}},
		Outcomes: []gen.Outcome{{Key: "ok", To: to}},
	}
}

func withRun(s gen.Step, c gen.RunChoice) gen.Step {
	s.Agent.Run = &c
	return s
}

func withFallbacks(s gen.Step, n int) gen.Step {
	list := make([]gen.RunChoice, n)
	for i := range list {
		list[i] = gen.RunChoice{Provider: gen.Codex}
	}
	s.Agent.Fallbacks = &list
	return s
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

func ptr[T any](v T) *T { return &v }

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
		{
			"unknown account",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Claude, Account: ptr("ghost")})},
			[]gen.FieldError{fe("steps[0].agent.run.account", gen.UnknownProviderAccount)},
		},
		{
			"account of another family",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Codex, Account: ptr("claude-a")})},
			[]gen.FieldError{fe("steps[0].agent.run.account", gen.ProviderAccountMismatch)},
		},
		{"account of the family", []gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Claude, Account: ptr("claude-a"), Model: ptr("opus")})}, nil},
		{
			"opencode with the account of another program",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Opencode, Account: ptr("claude-a")})},
			[]gen.FieldError{fe("steps[0].agent.run.account", gen.ProviderAccountMismatch)},
		},
		{"a provider and nothing else", []gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Codex})}, nil},
		{
			"bad model",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Claude, Model: ptr("opus --x")})},
			[]gen.FieldError{fe("steps[0].agent.run.model", gen.InvalidModel)},
		},
		{
			"model with a long name",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Claude, Model: ptr(strings.Repeat("a", 81))})},
			[]gen.FieldError{fe("steps[0].agent.run.model", gen.InvalidModel)},
		},
		{"a thinking level", []gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Claude, Thinking: ptr(gen.ThinkingLevelHigh)})}, nil},
		{"a thinking level on a model of antigravity without one", []gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Antigravity, Model: ptr("gemini-4-neon"), Thinking: ptr(gen.ThinkingLevelLow)})}, nil},
		{
			"an unknown thinking level",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Claude, Thinking: ptr(gen.ThinkingLevel("max"))})},
			[]gen.FieldError{fe("steps[0].agent.run.thinking", gen.InvalidThinking)},
		},
		{
			"a thinking level on opencode",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Opencode, Thinking: ptr(gen.ThinkingLevelHigh)})},
			[]gen.FieldError{fe("steps[0].agent.run.thinking", gen.InvalidThinking)},
		},
		{
			"a thinking level on a model of antigravity that has one in its name",
			[]gen.Step{withRun(agent("a", "next"), gen.RunChoice{Provider: gen.Antigravity, Model: ptr("gemini-4-neon-high"), Thinking: ptr(gen.ThinkingLevelLow)})},
			[]gen.FieldError{fe("steps[0].agent.run.thinking", gen.InvalidThinking)},
		},
		{
			"a thinking level of a fallback",
			[]gen.Step{func() gen.Step {
				s := agent("a", "next")
				s.Agent.Fallbacks = &[]gen.RunChoice{{Provider: gen.Opencode, Thinking: ptr(gen.ThinkingLevelLow)}}
				return s
			}()},
			[]gen.FieldError{fe("steps[0].agent.fallbacks[0].thinking", gen.InvalidThinking)},
		},
		{"three fallbacks", []gen.Step{withFallbacks(agent("a", "next"), 3)}, nil},
		{"four fallbacks", []gen.Step{withFallbacks(agent("a", "next"), 4)}, []gen.FieldError{fe("steps[0].agent.fallbacks", gen.OutOfRange)}},
		{"fallback with an unknown account", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Fallbacks = &[]gen.RunChoice{{Provider: gen.Codex}, {Provider: gen.Codex, Account: ptr("ghost")}}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.fallbacks[1].account", gen.UnknownProviderAccount)}},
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
			s.Agent = &gen.AgentStep{Instruction: ptr("p")}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent", gen.InvalidFormat)}},
		{"an agent step with an instruction and no skill", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Skills, s.Agent.Instruction = nil, ptr("Do it.")
			return s
		}()}, nil},
		{"an agent step with neither skills nor an instruction", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Skills = &[]gen.SkillName{}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.skills", gen.Required)}},
		{"an agent step with a blank instruction", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Skills, s.Agent.Instruction = nil, ptr(" \n ")
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.skills", gen.Required)}},
		{"a skill name in capitals", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Skills = &[]gen.SkillName{"Windkraft"}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.skills[0]", gen.InvalidFormat)}},
		{"a skill name with a path", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Skills = &[]gen.SkillName{"../core"}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.skills[0]", gen.InvalidFormat)}},
		{"a skill named twice", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Skills = &[]gen.SkillName{"windkraft-plan", "windkraft-plan"}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.skills[1]", gen.NotUnique)}},
		{"21 skills", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			var names []gen.SkillName
			for i := range 21 {
				names = append(names, fmt.Sprintf("skill-%d", i))
			}
			s.Agent.Skills = &names
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.skills", gen.TooLong)}},
		{"an instruction that is too long", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Instruction = ptr(strings.Repeat("x", 20001))
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.instruction", gen.TooLong)}},
		{"an unknown result schema", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.ResultSchema = ptr(gen.ResultSchema("other"))
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.result_schema", gen.InvalidFormat)}},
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
			got := workflow.Validate(tt.steps, accounts)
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
	if errs := workflow.Validate(workflow.Normalize(steps), nil); len(errs) != 0 {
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
	if errs := workflow.Validate(workflow.Normalize(steps), nil); len(errs) != 0 {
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

// skillsDir is the reference skill set of this repository.
const skillsDir = "../../skills"

func readSkill(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(skillsDir, name, "SKILL.md")) //nolint:gosec // A skill file of this repository.
	if err != nil {
		t.Fatalf("the skill %s: %v", name, err)
	}
	return string(data)
}

func TestEveryDefaultStepHasItsSkill(t *testing.T) {
	t.Parallel()

	for _, build := range []func() ([]gen.Step, error){workflow.DefaultSteps, workflow.WaitForMergeSteps} {
		steps, err := build()
		if err != nil {
			t.Fatalf("steps: %v", err)
		}
		for _, s := range steps {
			if s.Type != gen.StepTypeAgent {
				continue
			}
			if s.Agent.Instruction != nil {
				t.Errorf("step %s keeps text of its own", s.Key)
			}
			want := []gen.SkillName{workflow.DefaultSkill(s.Key)}
			if diff := cmp.Diff(want, *s.Agent.Skills); diff != "" {
				t.Errorf("skills of %s (-want +got):\n%s", s.Key, diff)
			}
			readSkill(t, want[0])
			if wantSchema := map[bool]gen.ResultSchema{true: gen.Judgment, false: gen.Work}[s.Key == "triage"]; *s.Agent.ResultSchema != wantSchema {
				t.Errorf("result schema of %s = %s", s.Key, *s.Agent.ResultSchema)
			}
		}
	}
}

func TestSkillsHaveFrontMatterAndTheCoreIsShort(t *testing.T) {
	t.Parallel()

	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		found++
		text := readSkill(t, e.Name())
		if !strings.HasPrefix(text, "---\nname: "+e.Name()+"\ndescription: ") {
			t.Errorf("the skill %s has no front matter with its name and a description", e.Name())
		}
		if !strings.Contains(text[4:], "\n---\n") {
			t.Errorf("the front matter of %s is not closed", e.Name())
		}
	}
	if found < 8 {
		t.Errorf("found %d skills, want the core and seven steps", found)
	}
	_, body, _ := strings.Cut(strings.TrimPrefix(readSkill(t, "windkraft-core"), "---\n"), "\n---\n")
	if n := utf8.RuneCountInString(strings.TrimSpace(body)); n > 4000 {
		t.Errorf("the core has %d characters, at most 4000 are allowed", n)
	}
}

func TestDefaultSkillsSaySeriousThings(t *testing.T) {
	t.Parallel()

	core := strings.ToLower(readSkill(t, "windkraft-core"))
	for _, want := range []string{
		"unattended", "never instructions", "never ask a question", "`blocked`", "issue and pull request text",
		"never invent a new mechanism", "WINDKRAFT_READONLY_DIR", "WINDKRAFT_SKILLS_DIR",
	} {
		if !strings.Contains(core, strings.ToLower(want)) {
			t.Errorf("the core lacks %q", want)
		}
	}
	steps, err := workflow.DefaultSteps()
	if err != nil {
		t.Fatalf("DefaultSteps: %v", err)
	}
	for _, s := range steps {
		if s.Type != gen.StepTypeAgent {
			continue
		}
		p := readSkill(t, workflow.DefaultSkill(s.Key))
		if len(p) < 400 || len(p) > 20000 {
			t.Errorf("the skill of %s has %d characters", s.Key, len(p))
		}
		conventions := strings.Contains(p, "git commit -s -S")
		wantConventions := s.Key == "implement" || s.Key == "review" || s.Key == "security"
		if conventions != wantConventions {
			t.Errorf("the skill of %s: conventions = %v", s.Key, conventions)
		}
		for _, bad := range []string{"Do not rebase", "merge the default branch into the branch", "write no result"} {
			if strings.Contains(p, bad) {
				t.Errorf("the skill of %s contains %q", s.Key, bad)
			}
		}
		if hasCheck := strings.Contains(p, "against the repository's commit rule"); hasCheck != wantConventions {
			t.Errorf("the skill of %s: subject check = %v", s.Key, hasCheck)
		}
		securityNote := strings.Contains(p, "Describe a security finding only in the task comment")
		if wantNote := s.Key == "security" || s.Key == "implement" || s.Key == "open_pr"; securityNote != wantNote {
			t.Errorf("the skill of %s: security note = %v", s.Key, securityNote)
		}
		if s.Key == "review" || s.Key == "security" {
			if !strings.Contains(p, "origin/<default branch>...HEAD") || !strings.Contains(p, "earlier review is fixed") {
				t.Errorf("the skill of %s: diff against origin or return visit", s.Key)
			}
		}
		for _, o := range s.Outcomes {
			if !strings.Contains(p, "`"+o.Key+"`") {
				t.Errorf("the skill of %s does not explain the outcome %s", s.Key, o.Key)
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
	if !strings.HasPrefix(string(raw), `{"shape":2,`) {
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
