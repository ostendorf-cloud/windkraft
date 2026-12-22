// SPDX-License-Identifier: Elastic-2.0

package workflow_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// defaultPrompts are the default prompts of the last commit before the change, by step key.
// Take the file again with the merge base when main changes defaults/*.md before the merge.
func defaultPrompts(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("testdata/shape1_default_prompts.json")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// shape1 builds a document of shape 1 with one agent step.
func shape1(t *testing.T, key string, skip bool, prompt string) []byte {
	t.Helper()
	step := map[string]any{
		"key": key, "name": key, "type": "agent", "skip_for_user_tasks": skip,
		"agent":    map[string]any{"prompt": prompt, "timeout_seconds": 1800, "read_other_repositories": true},
		"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
	}
	raw, err := json.Marshal(map[string]any{"shape": 1, "steps": []any{step}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestLoadConvertsShape1(t *testing.T) {
	t.Parallel()

	defaults := defaultPrompts(t)
	tests := []struct {
		name       string
		key        string
		skip       bool
		prompt     string
		wantSkills []gen.SkillName
		wantText   string
		wantSchema gen.ResultSchema
	}{
		{"the default prompt of research", "research", false, defaults["research"], []gen.SkillName{"windkraft-research"}, "", gen.Work},
		{"the default prompt of plan", "plan", false, defaults["plan"], []gen.SkillName{"windkraft-plan"}, "", gen.Work},
		{"the default prompt of implement", "implement", false, defaults["implement"], []gen.SkillName{"windkraft-implement"}, "", gen.Work},
		{"the default prompt of review", "review", false, defaults["review"], []gen.SkillName{"windkraft-review"}, "", gen.Work},
		{"the default prompt of security", "security", false, defaults["security"], []gen.SkillName{"windkraft-security"}, "", gen.Work},
		{"the default prompt of the open pr step", "open_pr", false, defaults["open_pr"], []gen.SkillName{"windkraft-open-pr"}, "", gen.Work},
		{"the default prompt of triage", "triage", true, defaults["triage"], []gen.SkillName{"windkraft-triage"}, "", gen.Judgment},
		{"the default prompt with white space around it", "plan", false, "\n  " + defaults["plan"] + "\n\n", []gen.SkillName{"windkraft-plan"}, "", gen.Work},
		{"a custom prompt", "plan", false, "Plan it my way.", []gen.SkillName{}, "Plan it my way.", gen.Work},
		{"a custom prompt of a triage step", "triage", true, "Judge it.", []gen.SkillName{}, "Judge it.", gen.Judgment},
		{"a changed default prompt", "plan", false, defaults["plan"] + "\nAlso do this.", []gen.SkillName{}, defaults["plan"] + "\nAlso do this.", gen.Work},
		{"the prompt of another step", "plan", false, defaults["research"], []gen.SkillName{}, defaults["research"], gen.Work},
		{"an empty prompt", "plan", false, "", []gen.SkillName{"windkraft-plan"}, "", gen.Work},
		{"a step skipped for people that is no triage", "check", true, "Look.", []gen.SkillName{}, "Look.", gen.Judgment},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			steps, err := workflow.Load(shape1(t, tt.key, tt.skip, tt.prompt))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			a := steps[0].Agent
			if diff := cmp.Diff(tt.wantSkills, *a.Skills); diff != "" {
				t.Errorf("skills (-want +got):\n%s", diff)
			}
			got := ""
			if a.Instruction != nil {
				got = *a.Instruction
			}
			if got != tt.wantText {
				t.Errorf("instruction = %q, want %q", got, tt.wantText)
			}
			if *a.ResultSchema != tt.wantSchema {
				t.Errorf("result schema = %s, want %s", *a.ResultSchema, tt.wantSchema)
			}
			if *a.TimeoutSeconds != 1800 || !*a.ReadOtherRepositories {
				t.Errorf("the other fields of the step changed: %+v", a)
			}
			// What Load returns is a valid workflow of the current shape once an instruction or a skill is set.
			if len(*a.Skills) > 0 || got != "" {
				raw, err := workflow.Marshal(steps)
				if err != nil {
					t.Fatal(err)
				}
				if shape, _ := workflow.ShapeOf(raw); shape != workflow.CurrentShape {
					t.Errorf("shape = %d", shape)
				}
				if errs := workflow.ValidateStructure(steps); len(errs) != 0 {
					t.Errorf("invalid: %+v", errs)
				}
			}
		})
	}
}

func TestEveryDefaultPromptOfARelease(t *testing.T) {
	t.Parallel()
	// The prompt of every default step at the last release maps to its skill.
	for key, prompt := range defaultPrompts(t) {
		steps, err := workflow.Load(shape1(t, key, key == "triage", prompt))
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if got := *steps[0].Agent.Skills; len(got) != 1 || got[0] != workflow.DefaultSkill(key) || steps[0].Agent.Instruction != nil {
			t.Errorf("%s: skills = %v instruction = %v", key, got, steps[0].Agent.Instruction)
		}
	}
}

func TestLoadRefusesAnUnknownShape(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{`{"shape":0,"steps":[]}`, `{"shape":3,"steps":[]}`, `{"steps":[]}`} {
		if _, err := workflow.Load([]byte(raw)); err == nil {
			t.Errorf("Load accepted %s", raw)
		}
	}
}

func TestLoadKeepsTheChoicesOfAStep(t *testing.T) {
	t.Parallel()

	step := map[string]any{
		"key": "review", "name": "Review", "type": "agent",
		"agent": map[string]any{
			"run": map[string]any{"provider": "claude", "model": "opus"}, "fallbacks": []any{map[string]any{"provider": "codex"}}, "independent": true,
			"prompt": "Review it my way.",
		},
		"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
	}
	raw, err := json.Marshal(map[string]any{"shape": 1, "steps": []any{step}})
	if err != nil {
		t.Fatal(err)
	}
	steps, err := workflow.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := steps[0].Agent
	if a.Run == nil || a.Run.Provider != gen.Claude || a.Run.Model == nil || *a.Run.Model != "opus" {
		t.Errorf("run = %+v", a.Run)
	}
	if a.Fallbacks == nil || len(*a.Fallbacks) != 1 || (*a.Fallbacks)[0].Provider != gen.Codex {
		t.Errorf("fallbacks = %+v", a.Fallbacks)
	}
	if a.Independent == nil || !*a.Independent {
		t.Errorf("independent = %v", a.Independent)
	}
	if a.Instruction == nil || *a.Instruction != "Review it my way." {
		t.Errorf("instruction = %v", a.Instruction)
	}
}
