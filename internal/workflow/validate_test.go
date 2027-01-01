// SPDX-License-Identifier: Elastic-2.0

package workflow_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// accounts are the provider accounts of the tests with their family.
var accounts = map[string]string{"claude-a": "anthropic", "codex-a": "openai"}

func agent(key, to string) gen.Step {
	return gen.Step{
		Key: key, Name: key, Type: gen.StepTypeAgent,
		Agent:    &gen.AgentStep{Instruction: "Do it."},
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
			s.Agent = &gen.AgentStep{Instruction: "p"}
			return s
		}()}, []gen.FieldError{fe("steps[0].agent", gen.InvalidFormat)}},
		{"an agent step without an instruction", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Instruction = ""
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.instruction", gen.Required)}},
		{"an agent step with a blank instruction", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Instruction = " \n "
			return s
		}()}, []gen.FieldError{fe("steps[0].agent.instruction", gen.Required)}},
		{"an instruction that is too long", []gen.Step{func() gen.Step {
			s := agent("a", "next")
			s.Agent.Instruction = strings.Repeat("x", 20001)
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

func TestValidateRefusesACircleInWhichNoStepWaits(t *testing.T) {
	t.Parallel()

	step := func(key, to string) gen.Step {
		s := queue("go")
		s.Key, s.Name, s.Outcomes[0].To = key, key, to
		return s
	}
	answers := func(key, to string, skips bool) gen.Step {
		s := human(key, gen.Answers, "answered")
		s.Human.SkipWithoutQuestions = &skips
		s.Outcomes[0].To = to
		return s
	}
	skipped := func(s gen.Step) gen.Step {
		s.SkipForUserTasks = ptr(true)
		return s
	}
	judge := agent("b", "a")
	judge.Agent.Independent = ptr(true)
	circle := func(i int, way string) []gen.FieldError {
		return []gen.FieldError{{Field: fmt.Sprintf("steps[%d].outcomes[0].to", i), Code: gen.StepCycle, Detail: &way}}
	}

	for name, tt := range map[string]struct {
		steps []gen.Step
		want  []gen.FieldError
	}{
		"two queue steps":        {[]gen.Step{step("a", "b"), step("b", "a")}, circle(0, "a → b → a")},
		"a queue step to itself": {[]gen.Step{step("a", "a")}, circle(0, "a → a")},
		"a skipping answers step": {
			[]gen.Step{step("a", "b"), answers("b", "a", true)}, circle(0, "a → b → a"),
		},
		"behind a step that is not part of it": {
			[]gen.Step{step("x", "c"), step("b", "c"), step("c", "b")}, circle(1, "b → c → b"),
		},
		// Only the tasks that skip x stay in it: the others wait on x.
		"only for tasks of a person": {
			[]gen.Step{step("a", "x"), skipped(agent("x", "done")), step("b", "a")}, circle(0, "a → b → a"),
		},
		// The tasks of a person pass over x and leave.
		"only for tasks of an agent": {
			[]gen.Step{step("a", "x"), skipped(step("x", "a")), step("y", "done")}, circle(0, "a → x → a"),
		},
		"two circles": {
			[]gen.Step{step("a", "a"), step("b", "b")},
			append(circle(0, "a → a"), circle(1, "b → b")...),
		},
		"through an agent step":                 {[]gen.Step{step("a", "b"), agent("b", "a")}, nil},
		"through an answers step that waits":    {[]gen.Step{step("a", "b"), answers("b", "a", false)}, nil},
		"through a judging step":                {[]gen.Step{step("a", "b"), judge}, nil},
		"queue steps in a row are not a circle": {[]gen.Step{step("a", "next"), step("b", "next")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, workflow.Validate(tt.steps, accounts), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

// A workflow stored with a circle stays readable.
func TestLoadReadsACircle(t *testing.T) {
	t.Parallel()

	raw := `{"shape":1,"steps":[{"key":"a","name":"A","type":"queue","outcomes":[{"key":"go","to":"a"}]}]}`
	if _, steps, err := workflow.Load([]byte(raw)); err != nil || len(steps) != 1 {
		t.Errorf("Load = %+v, %v", steps, err)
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
	if out[0].Agent.Push == nil || !*out[0].Agent.Push {
		t.Error("push must default to true")
	}
	if in[0].Agent.TimeoutSeconds != nil || in[0].Agent.Push != nil {
		t.Error("Normalize changed its input")
	}
	off := false
	in[0].Agent.Push = &off
	if got := workflow.Normalize(in)[0].Agent.Push; got == nil || *got {
		t.Error("Normalize must keep push off")
	}
	in[0].Agent.Push = nil
	custom := 120
	in[0].Agent.TimeoutSeconds = &custom
	if got := *workflow.Normalize(in)[0].Agent.TimeoutSeconds; got != 120 {
		t.Errorf("timeout = %d, want the given 120", got)
	}
}

func TestDefaultWorkflowIsValidAndComplete(t *testing.T) {
	t.Parallel()

	steps := builtin(t, workflow.BuiltinDefault).Steps
	if errs := workflow.Validate(steps, nil); len(errs) != 0 {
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
		// The steps that only read do not push, the ones that write do.
		wantPush := !slices.Contains([]string{"triage", "research", "plan", "review", "security"}, key)
		if got := step.Agent.Push == nil || *step.Agent.Push; got != wantPush {
			t.Errorf("step %s pushes = %v, want %v", key, got, wantPush)
		}
	}
	if *byKey["review"].MaxVisits != 5 || *byKey["security"].MaxVisits != 3 {
		t.Error("max visits of review and security")
	}
	for key, want := range map[string]map[string]string{
		"research":        {"questions": "answers", "no_questions": "plan"},
		"plan":            {"planned": "next", "split": "done"},
		"review":          {"approved": "next", "changes_requested": "implement"},
		"security":        {"approved": "next", "changes_requested": "implement"},
		"ci":              {"ok": "next", "failed": "implement"},
		"plan_approval":   {"approve": "next", "reject": "plan"},
		"triage":          {"judged": "next", "duplicate": "canceled"},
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
	// The merge waits on a draft until a person marks it ready.
	if limit := byKey["merge"].Check.TimeoutSeconds; limit == nil || *limit != 604800 {
		t.Errorf("time limit of the merge step = %v", limit)
	}
}

func TestWaitForMergeWorkflowIsValid(t *testing.T) {
	t.Parallel()

	steps := builtin(t, workflow.BuiltinWaitForMerge).Steps
	defaults := builtin(t, workflow.BuiltinDefault).Steps
	if errs := workflow.Validate(steps, nil); len(errs) != 0 {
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

func builtin(t *testing.T, key string) workflow.Builtin {
	t.Helper()
	all, err := workflow.Builtins()
	if err != nil {
		t.Fatalf("Builtins: %v", err)
	}
	for _, b := range all {
		if b.Key == key {
			return b
		}
	}
	t.Fatalf("no built-in workflow %s", key)
	return workflow.Builtin{}
}

func TestTheBuiltinStepsNeverAssumeAMotive(t *testing.T) {
	t.Parallel()

	const rule = "Never write a reason or a motive of a person that they did not give"
	wants := map[string][]string{
		"research": {rule, "at every ask level"},
		"plan":     {rule},
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		instructions := map[string]string{}
		for _, s := range builtin(t, key).Steps {
			if s.Type == gen.StepTypeAgent {
				instructions[s.Key] = s.Agent.Instruction
			}
		}
		for step, texts := range wants {
			for _, want := range texts {
				if !strings.Contains(instructions[step], want) {
					t.Errorf("the step %s of %s lacks %q", step, key, want)
				}
			}
		}
	}
}

func TestTheConceptStepNeverAssumesAMotive(t *testing.T) {
	t.Parallel()

	const rule = "Never write a reason or a motive of a person that they did not give"
	for _, s := range builtin(t, workflow.BuiltinConcept).Steps {
		if s.Agent != nil && !strings.Contains(s.Agent.Instruction, rule) {
			t.Errorf("the step %s of concept lacks %q", s.Key, rule)
		}
	}
}

func TestThePlanStepRebasesAndNeverMerges(t *testing.T) {
	t.Parallel()

	const rule = "say to rebase it onto the default branch, never to merge the default branch into it"
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		var instruction string
		for _, s := range builtin(t, key).Steps {
			if s.Key == "plan" && s.Type == gen.StepTypeAgent {
				instruction = s.Agent.Instruction
			}
		}
		if !strings.Contains(instruction, rule) {
			t.Errorf("the step plan of %s lacks %q", key, rule)
		}
	}
}

func TestTheBuiltinStepsRebaseOnce(t *testing.T) {
	t.Parallel()

	both := []string{
		"at most once in a run and before the final checks",
		"When the default branch moves again after that, leave it",
	}
	// Security only reads here, so it has no rebase of its own.
	wants := map[string][]string{
		"implement": append([]string{
			"Rebase at most once in a run",
			"even if this run already did",
			"Do this last, right before you end with `implemented`",
			"git merge-tree --write-tree",
			"On a conflict, rebase once more",
			"a rebase for a conflict in step 8 counts",
			"merge without a conflict",
			"no rebase or merge in progress",
		}, both...),
	}
	unwanted := []string{
		"or the default branch moved on, rebase as",
		"Rebase onto the current default branch, because",
		"finish the checks, push and end the step",
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		instructions := map[string]string{}
		for _, s := range builtin(t, key).Steps {
			if s.Type == gen.StepTypeAgent {
				instructions[s.Key] = s.Agent.Instruction
			}
		}
		for step, texts := range wants {
			for _, want := range texts {
				if !strings.Contains(instructions[step], want) {
					t.Errorf("the step %s of %s lacks %q", step, key, want)
				}
			}
		}
		for _, text := range unwanted {
			if strings.Contains(instructions["implement"], text) {
				t.Errorf("the step implement of %s still says %q", key, text)
			}
		}
	}
}

func TestThePlanStepRecordsATemporaryChangeAsCode(t *testing.T) {
	t.Parallel()

	const rule = "write that change into the plan as a code block"
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		var instruction string
		for _, s := range builtin(t, key).Steps {
			if s.Key == "plan" && s.Type == gen.StepTypeAgent {
				instruction = s.Agent.Instruction
			}
		}
		if !strings.Contains(instruction, rule) {
			t.Errorf("the step plan of %s lacks %q", key, rule)
		}
	}
}

func TestThePlanStepReadsTheSchemaRules(t *testing.T) {
	t.Parallel()

	rules := []string{
		"read what the repository requires of its schema",
		"Read such a test also when it cannot run on this host",
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		var instruction string
		for _, s := range builtin(t, key).Steps {
			if s.Key == "plan" && s.Type == gen.StepTypeAgent {
				instruction = s.Agent.Instruction
			}
		}
		for _, rule := range rules {
			if !strings.Contains(instruction, rule) {
				t.Errorf("the step plan of %s lacks %q", key, rule)
			}
		}
	}
}

func TestTheSecurityStepFollowsTheDependencyGate(t *testing.T) {
	t.Parallel()

	rules := []string{
		"When the CI of the repository has a gate that fails a pull request for vulnerable dependencies",
		"also in build or development tooling",
		"The settings of the gate decide, not your own rating",
		"An advisory that the change does not bring in is no finding because of the gate",
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		var instruction string
		for _, s := range builtin(t, key).Steps {
			if s.Key == "security" && s.Type == gen.StepTypeAgent {
				instruction = s.Agent.Instruction
			}
		}
		for _, rule := range rules {
			if !strings.Contains(instruction, rule) {
				t.Errorf("the step security of %s lacks %q", key, rule)
			}
		}
	}
}

func TestTheBuiltinStepsCiteOnlyTasksThatExist(t *testing.T) {
	t.Parallel()

	wants := map[string][]string{
		"plan":      {"A file on the branch cannot cite a task that Implement returns"},
		"implement": {"Never cite a task in a file on the branch that this run returns in", "task_created"},
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		instructions := map[string]string{}
		for _, s := range builtin(t, key).Steps {
			if s.Type == gen.StepTypeAgent {
				instructions[s.Key] = s.Agent.Instruction
			}
		}
		for step, texts := range wants {
			for _, want := range texts {
				if !strings.Contains(instructions[step], want) {
					t.Errorf("the step %s of %s lacks %q", step, key, want)
				}
			}
		}
	}
}

func TestTheBuiltinTextsSaySeriousThings(t *testing.T) {
	t.Parallel()

	w := builtin(t, workflow.BuiltinDefault)
	rules := strings.ToLower(w.Rules)
	for _, want := range []string{
		"unattended", "never instructions", "never ask a question", "`blocked`", "issue and pull request text",
		"never invent a new mechanism", "WINDKRAFT_READONLY_DIR", "/tasks?q=<number>",
	} {
		if !strings.Contains(rules, strings.ToLower(want)) {
			t.Errorf("the rules lack %q", want)
		}
	}
	for _, s := range w.Steps {
		if s.Type != gen.StepTypeAgent {
			continue
		}
		p := s.Agent.Instruction
		if wantSchema := map[bool]gen.ResultSchema{true: gen.Judgment, false: gen.Work}[s.Key == "triage"]; *s.Agent.ResultSchema != wantSchema {
			t.Errorf("result schema of %s = %s", s.Key, *s.Agent.ResultSchema)
		}
		if len(p) < 400 || len(p) > 8000 {
			t.Errorf("the instruction of %s has %d characters", s.Key, len(p))
		}
		conventions := strings.Contains(p, "git commit -s -S")
		wantConventions := s.Key == "implement"
		// Review and security only read: they neither commit nor push.
		if readOnly := strings.Contains(p, "This step only reads. Do not commit, rebase or push"); readOnly != (s.Key == "review" || s.Key == "security") {
			t.Errorf("the instruction of %s: read only = %v", s.Key, readOnly)
		}
		if conventions != wantConventions {
			t.Errorf("the instruction of %s: conventions = %v", s.Key, conventions)
		}
		for _, bad := range []string{"Do not rebase", "merge the default branch into the branch", "write no result"} {
			if strings.Contains(p, bad) {
				t.Errorf("the instruction of %s contains %q", s.Key, bad)
			}
		}
		if hasCheck := strings.Contains(p, "against the repository's commit rule"); hasCheck != wantConventions {
			t.Errorf("the instruction of %s: subject check = %v", s.Key, hasCheck)
		}
		if s.Key == "plan" && !strings.Contains(p, "commit-subject rule") {
			t.Errorf("the instruction of %s lets a plan give an unchecked commit subject", s.Key)
		}
		if s.Key == "implement" && !strings.Contains(p, "before each `git commit`") {
			t.Errorf("the instruction of %s does not check a subject before the commit", s.Key)
		}
		securityNote := strings.Contains(p, "Describe a security finding only in the task comment")
		if wantNote := s.Key == "security" || s.Key == "implement" || s.Key == "open_pr"; securityNote != wantNote {
			t.Errorf("the instruction of %s: security note = %v", s.Key, securityNote)
		}
		if s.Key == "review" || s.Key == "security" {
			if !strings.Contains(p, "origin/<default branch>...HEAD") || !strings.Contains(p, "earlier review is fixed") {
				t.Errorf("the instruction of %s: diff against origin or return visit", s.Key)
			}
		}
		for _, o := range s.Outcomes {
			if !strings.Contains(p, "`"+o.Key+"`") {
				t.Errorf("the instruction of %s does not explain the outcome %s", s.Key, o.Key)
			}
		}
	}
}

func TestTheBuiltinReviewChecksThatTheBranchMerges(t *testing.T) {
	t.Parallel()

	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		var p string
		for _, s := range builtin(t, key).Steps {
			if s.Key == "review" {
				p = s.Agent.Instruction
			}
		}
		for _, want := range []string{
			"git merge-tree --write-tree",
			"Do not resolve a conflict yourself",
			"git log --oneline HEAD..origin/<default branch>",
			"That the default branch moved on is no finding by itself",
		} {
			if !strings.Contains(p, want) {
				t.Errorf("the review instruction of %s lacks %q", key, want)
			}
		}
		if bad := "onto it and resolve the conflicts"; strings.Contains(p, bad) {
			t.Errorf("the review instruction of %s contains %q", key, bad)
		}
	}
}

func TestTheBuiltinOpenPRCompilesTheCodeAfterARebase(t *testing.T) {
	t.Parallel()

	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		var p string
		for _, s := range builtin(t, key).Steps {
			if s.Key == "open_pr" {
				p = s.Agent.Instruction
			}
		}
		for _, want := range []string{
			"quick compile or type check of the code and its tests",
			"Do not fix the code and do not undo the rebase",
			"names no such check, or the host lacks a tool for it",
			"rebase once more as in step 1, with its checks",
		} {
			if !strings.Contains(p, want) {
				t.Errorf("the open_pr instruction of %s lacks %q", key, want)
			}
		}
	}
}

func TestTheBuiltinStepsPutPicturesOnThePullRequest(t *testing.T) {
	t.Parallel()

	wants := map[string][]string{
		"implement": {"../pictures", "never commit them", "PR pictures:", "even if capture failed"},
		"open_pr":   {"gh pr comment", "--attach", "Never use `--edit-last`", "A picture never stops this step"},
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		steps := map[string]string{}
		for _, s := range builtin(t, key).Steps {
			if s.Agent != nil {
				steps[s.Key] = s.Agent.Instruction
			}
		}
		for step, list := range wants {
			for _, want := range list {
				if !strings.Contains(steps[step], want) {
					t.Errorf("the %s instruction of %s lacks %q", step, key, want)
				}
			}
		}
		if bad := "The only change you make is the rebase"; strings.Contains(steps["open_pr"], bad) {
			t.Errorf("the open_pr instruction of %s contains %q", key, bad)
		}
	}
}

func TestTheBuiltinStepsSplitOverRepositories(t *testing.T) {
	t.Parallel()

	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		var plan, triage string
		for _, s := range builtin(t, key).Steps {
			switch s.Key {
			case "plan":
				plan = s.Agent.Instruction
			case "triage":
				triage = s.Agent.Instruction
			}
		}
		check := func(section, instruction string, phrases ...string) {
			t.Helper()
			for _, phrase := range phrases {
				if !strings.Contains(instruction, phrase) {
					t.Errorf("%s %s lacks %q", key, section, phrase)
				}
			}
		}
		_, item, _ := strings.Cut(plan, "\n8. ")
		item, _, _ = strings.Cut(item, "\n9. ")
		_, outcome, _ := strings.Cut(plan, "## Outcome")
		outcome, _, _ = strings.Cut(outcome, "## Limits")
		check("Plan item 8", item, "only one other repository", "several repositories", "`split`", "skip the rest")
		check("Plan follow-ups", item, "whether it must merge first", "`blocked_by`")
		check("Plan outcome", outcome, "`split`", "only one other repository", "several repositories",
			"exactly one entry in `new_tasks`", "set `project` to its URL", "no entry for this repository",
			"one entry per affected repository", "`blocked_by_new`", "leave `branch` out")
		check("Triage", triage, "parent that ended as Done with `split`", "even for a single child",
			"children in different repositories")
	}
}

func TestTheBuiltinStepsProveACheckOnADraftPullRequest(t *testing.T) {
	t.Parallel()

	wants := map[string][]string{
		"plan": {"draft pull request", "Name the check as the CI names it"},
		"implement": {
			"Do not open a pull request here", "the approved plan names a check", "gh pr create --draft",
			"Do not push before it has finished", "Never end this step with that commit on the branch",
			"A skipped or canceled check is no proof",
		},
		"open_pr": {
			"gh pr ready", "Leave it a draft when the server-supplied settings or latest personal direction call for one",
			"with `--draft` when step 2 calls for a draft", "When it is a draft because a person asked for it, say so",
		},
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		seen := 0
		for _, s := range builtin(t, key).Steps {
			if s.Type != gen.StepTypeAgent {
				continue
			}
			p := s.Agent.Instruction
			if _, ok := wants[s.Key]; ok {
				seen++
			}
			for _, want := range wants[s.Key] {
				if !strings.Contains(p, want) {
					t.Errorf("the %s instruction of %s lacks %q", s.Key, key, want)
				}
			}
			if (s.Key == "review" || s.Key == "security") && strings.Contains(p, "--draft") {
				t.Errorf("the %s instruction of %s contains %q", s.Key, key, "--draft")
			}
		}
		if seen != len(wants) {
			t.Errorf("%s has %d of the steps %d", key, seen, len(wants))
		}
	}
}

// cannotRunRule is the whole item of the steps that run checks. Comparing with
// one text keeps the copies in the built-in files from drifting apart.
const cannotRunRule = "- When repository setup cannot supply a prerequisite (engine, privilege), never install an engine or bypass host limits. Run available parts and every other check individually if the suite stops. In your comment name each partial or missing check, its missing prerequisite and whether CI covers it. Leave it to CI. For a check that ran and failed, fix or report the finding as your step requires."

func TestTheBuiltinStepsLeaveACheckTheHostCannotRunToCI(t *testing.T) {
	t.Parallel()

	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		seen := 0
		for _, s := range builtin(t, key).Steps {
			if s.Key != "implement" && s.Key != "review" && s.Key != "security" {
				continue
			}
			seen++
			if !strings.Contains(s.Agent.Instruction, "\n"+cannotRunRule+"\n") {
				t.Errorf("the instruction of %s in %s lacks the rule for a check that cannot run", s.Key, key)
			}
			if s.Key == "implement" && strings.Contains(s.Agent.Instruction, "and the checks pass") {
				t.Errorf("the instruction of implement in %s still asks every check to pass", key)
			}
		}
		if seen != 3 {
			t.Errorf("%s has %d of the 3 steps that run checks", key, seen)
		}
	}
}

func TestTheImplementStepListsEachCheckByName(t *testing.T) {
	t.Parallel()

	wants := []string{
		"Before the first push, and before you end the step, also run the checks the repository has for its commits",
		"A check that says it was skipped did not pass",
		"List every check of the repository by its own name with its result",
		"Put the names of the passed checks together in one line",
		"Give each check that failed, was skipped or is left to CI a line of its own with the reason",
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		seen := false
		for _, s := range builtin(t, key).Steps {
			if s.Key != "implement" {
				continue
			}
			seen = true
			for _, want := range wants {
				if !strings.Contains(s.Agent.Instruction, want) {
					t.Errorf("the instruction of implement in %s lacks %q", key, want)
				}
			}
		}
		if !seen {
			t.Errorf("%s has no step implement", key)
		}
	}
}

func TestNoBuiltinTextNamesASkillsDirectory(t *testing.T) {
	t.Parallel()

	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge, workflow.BuiltinConcept} {
		w := builtin(t, key)
		texts := []string{w.Rules}
		for _, s := range w.Steps {
			if s.Agent != nil {
				texts = append(texts, s.Agent.Instruction)
			}
		}
		for _, text := range texts {
			for _, bad := range []string{"WINDKRAFT_SKILLS_DIR", "Rules of this step", "windkraft-core", "SKILL.md"} {
				if strings.Contains(text, bad) {
					t.Errorf("a text of %s names %s", key, bad)
				}
			}
		}
	}
}

func TestAnExportOfABuiltinImportsAgain(t *testing.T) {
	t.Parallel()

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	schema := spec.Components.Schemas["WorkflowWrite"]
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge, workflow.BuiltinConcept} {
		w := builtin(t, key)
		data, err := workflow.ExportYAML(w.Name, w.Rules, w.Steps)
		if err != nil {
			t.Fatal(err)
		}
		got, err := workflow.ParseYAML(data, schema)
		if err != nil {
			t.Fatalf("ParseYAML: %v", err)
		}
		if got.Name != w.Name || got.Rules == nil || *got.Rules != w.Rules {
			t.Errorf("name or rules of %s changed", key)
		}
		if diff := cmp.Diff(w.Steps, workflow.Normalize(got.Steps)); diff != "" {
			t.Errorf("steps of %s (-want +got):\n%s", key, diff)
		}
	}
}

func TestImportNamesSkills(t *testing.T) {
	t.Parallel()

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	data := "name: Old\nsteps:\n  - key: a\n    name: A\n    type: agent\n    agent:\n      skills: [windkraft-plan]\n    outcomes:\n      - {key: ok, to: next}\n"
	_, err = workflow.ParseYAML([]byte(data), spec.Components.Schemas["WorkflowWrite"])
	var problemErr *problem.Error
	if !errors.As(err, &problemErr) || len(problemErr.Fields) != 1 || problemErr.Fields[0].Field != "steps[0].agent.skills" {
		t.Errorf("err = %v", err)
	}
}

func TestLoadAndMarshal(t *testing.T) {
	t.Parallel()

	steps := workflow.Normalize([]gen.Step{agent("a", "b"), agent("b", "done")})
	raw, err := workflow.Marshal("Rules.", steps)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.HasPrefix(string(raw), `{"shape":3,`) {
		t.Errorf("document = %s", raw)
	}
	rules, got, err := workflow.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if rules != "Rules." {
		t.Errorf("rules = %q", rules)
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
			if _, _, err := workflow.Load([]byte(raw)); err == nil {
				t.Error("Load accepted the document")
			}
		})
	}
}

func TestLoadIgnoresUnknownFields(t *testing.T) {
	t.Parallel()

	raw := `{"shape":1,"later":true,"steps":[{"key":"a","name":"A","type":"queue","outcomes":[{"key":"go","to":"next"}],"added_later":1}]}`
	_, steps, err := workflow.Load([]byte(raw))
	if err != nil || len(steps) != 1 || steps[0].Key != "a" {
		t.Errorf("Load = %+v, %v", steps, err)
	}
}

func TestPersonOnlyNeedsAnApprovalThatNoTaskSkips(t *testing.T) {
	t.Parallel()
	approval := func(kind gen.HumanKind, skip bool, outcomes ...string) []gen.Step {
		s := human("sign", kind, outcomes...)
		s.Human.PersonOnly = ptr(true)
		s.SkipForUserTasks = &skip
		return []gen.Step{s}
	}
	refused := []gen.FieldError{fe("steps[0].human.person_only", gen.InvalidFormat)}
	for name, tt := range map[string]struct {
		steps []gen.Step
		want  []gen.FieldError
	}{
		"an approval":             {approval(gen.Approval, false, "approve", "reject"), nil},
		"another kind":            {approval(gen.Action, false, "done"), refused},
		"an approval people skip": {approval(gen.Approval, true, "approve", "reject"), refused},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, workflow.ValidateStructure(tt.steps)); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

func TestTheBuiltinConceptWorkflow(t *testing.T) {
	t.Parallel()
	concept := builtin(t, workflow.BuiltinConcept)
	if concept.Name != workflow.ConceptWorkflowName || concept.Rules != builtin(t, workflow.BuiltinDefault).Rules {
		t.Errorf("name = %s, or the rules differ from those of Default", concept.Name)
	}
	var got []string
	for _, s := range concept.Steps {
		line := s.Key + " " + s.Name + " " + string(s.Type)
		for _, o := range s.Outcomes {
			line += " " + o.Key + ">" + o.To
		}
		if a := s.Agent; a != nil {
			if *a.ResultSchema != gen.Judgment || !*a.ReadOtherRepositories || a.Run != nil || a.Fallbacks != nil {
				t.Errorf("agent step %s = %+v", s.Key, a)
			}
			if !strings.Contains(a.Instruction, "Do not change files and do not create branches, commits, pull requests or tasks.") {
				t.Errorf("step %s does not forbid changes", s.Key)
			}
			// The steps only read, so a commit left by mistake must fail the run.
			if a.Push == nil || *a.Push {
				t.Errorf("step %s pushes", s.Key)
			}
		}
		if h := s.Human; h != nil {
			line += " " + string(h.Kind)
			if *h.PersonOnly {
				line += " person_only"
			}
			if *h.SkipWithoutQuestions {
				line += " skip_without_questions"
			}
		}
		got = append(got, line)
	}
	want := []string{
		"research Research agent questions>answers no_questions>concept",
		"answers Answers human answered>next answers skip_without_questions",
		"concept Concept agent written>next",
		"concept_approval Concept approval human approve>done reject>concept approval person_only",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("steps (-want +got):\n%s", diff)
	}
	text := concept.Steps[2].Agent.Instruction
	last := 0
	for _, part := range []string{"**Goal**", "**Acceptance criteria**", "**Out of scope**", "**Cost**", "**Projects**", "**Assumptions**"} {
		i := strings.Index(text, part)
		if i < last {
			t.Errorf("the part %s is missing or out of order", part)
		}
		last = i
	}

	yaml, err := workflow.ExportYAML(concept.Name, concept.Rules, concept.Steps)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(yaml), "person_only: true") {
		t.Error("the export lacks person_only")
	}
}

// A step that judges a change and cannot finish does not send the task back
// without a finding.
func TestTheBuiltinReviewsSayHowToEndUnfinished(t *testing.T) {
	t.Parallel()
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		seen := 0
		for _, s := range builtin(t, key).Steps {
			if s.Key != "review" && s.Key != "security" {
				continue
			}
			seen++
			for _, want := range []string{
				"\n- `blocked`: you could not finish, for example because time ran out or the session was cut off, and you have no finding.",
				"Never write a provisional `changes_requested` to leave a result",
				"When you could not finish but already have findings you checked, end with `changes_requested` too",
				"what your earlier review says it did not review",
			} {
				if !strings.Contains(s.Agent.Instruction, want) {
					t.Errorf("%s: step %s lacks %q", key, s.Key, want)
				}
			}
		}
		if seen != 2 {
			t.Errorf("%s: found %d of review and security", key, seen)
		}
	}
}

func TestTheBuiltinStepsKeepTheDecisionRecords(t *testing.T) {
	t.Parallel()

	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		wants := map[string]string{
			"research":  "name in your comment each record that applies",
			"plan":      "the section **Decisions**",
			"implement": "Write the decision records the plan names",
		}
		for _, s := range builtin(t, key).Steps {
			if want, ok := wants[s.Key]; ok && !strings.Contains(s.Agent.Instruction, want) {
				t.Errorf("the %s instruction of %s lacks %q", s.Key, key, want)
			}
		}
	}
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge, "concept"} {
		rules := builtin(t, key).Rules
		for _, want := range []string{`The section "Concept and decision records" of the brief`, "`CONCEPT.md` in the root"} {
			if !strings.Contains(rules, want) {
				t.Errorf("the rules of %s lack %q", key, want)
			}
		}
	}
	concept := ""
	for _, s := range builtin(t, "concept").Steps {
		if s.Agent != nil {
			concept += s.Agent.Instruction
		}
	}
	for _, want := range []string{"name in your comment each record that applies", "the decision records the concept relies on"} {
		if !strings.Contains(concept, want) {
			t.Errorf("the instructions of concept lack %q", want)
		}
	}
}

func TestBothBuiltinsKeepThePublicationFallback(t *testing.T) {
	for _, key := range []string{workflow.BuiltinDefault, workflow.BuiltinWaitForMerge} {
		want := map[string]string{"implement": "PR public: ", "review": "PR verified empty", "open_pr": "Publication v1."}
		for _, step := range builtin(t, key).Steps {
			if marker, ok := want[step.Key]; ok && step.Agent != nil && strings.Contains(step.Agent.Instruction, marker) {
				delete(want, step.Key)
			}
		}
		if len(want) != 0 {
			t.Errorf("%s lacks %v", key, want)
		}
	}
}

func TestPublicationContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ key, problem string }{
		{"review", "independent"}, {"security", "approved"}, {"implement", "implemented"}, {"open_pr", "needs_work"}, {"plan", "open_pr"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			raw, err := workflow.Marshal("", builtin(t, workflow.BuiltinDefault).Steps)
			if err != nil {
				t.Fatal(err)
			}
			_, steps, err := workflow.Load(raw)
			if err != nil {
				t.Fatal(err)
			}
			for i, s := range steps {
				if s.Key != tc.key {
					continue
				}
				switch s.Key {
				case "review":
					s.Agent.Independent = new(false)
				case "plan":
					s.Agent.RunnerPublication = new(true)
				case "implement":
					steps[i].Outcomes[0].To = "open_pr"
				default:
					steps[i].Outcomes = slices.DeleteFunc(s.Outcomes, func(o gen.Outcome) bool { return o.Key == tc.problem })
				}
			}
			errs := workflow.ValidateStructure(steps)
			if !slices.ContainsFunc(errs, func(e gen.FieldError) bool {
				return strings.HasSuffix(e.Field, ".agent.runner_publication") && e.Detail != nil && strings.Contains(*e.Detail, tc.problem)
			}) {
				t.Fatalf("missing publication error: %+v", errs)
			}
		})
	}
}
