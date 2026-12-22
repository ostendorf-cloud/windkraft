// SPDX-License-Identifier: Elastic-2.0

package workflow_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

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

// builtinText is the instruction the built-in default workflow gives a step.
func builtinText(t *testing.T, key string) string {
	t.Helper()
	all, err := workflow.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range all[0].Steps {
		if s.Key == key {
			return strings.TrimSpace(s.Agent.Instruction)
		}
	}
	t.Fatalf("no built-in step %s", key)
	return ""
}

func TestLoadConvertsShape1(t *testing.T) {
	t.Parallel()

	defaults := defaultPrompts(t)
	tests := []struct {
		name       string
		key        string
		skip       bool
		prompt     string
		want       string
		wantSchema gen.ResultSchema
	}{
		{"the default prompt of research", "research", false, defaults["research"], builtinText(t, "research"), gen.Work},
		{"the default prompt of the open pr step", "open_pr", false, defaults["open_pr"], builtinText(t, "open_pr"), gen.Work},
		{"the default prompt of triage", "triage", true, defaults["triage"], builtinText(t, "triage"), gen.Judgment},
		{"the default prompt with white space around it", "plan", false, "\n  " + defaults["plan"] + "\n\n", builtinText(t, "plan"), gen.Work},
		{"a custom prompt", "plan", false, "Plan it my way.", "Plan it my way.", gen.Work},
		{"a custom prompt of a triage step", "triage", true, "Judge it.", "Judge it.", gen.Judgment},
		{"a changed default prompt", "plan", false, defaults["plan"] + "\nAlso do this.", strings.TrimSpace(defaults["plan"] + "\nAlso do this."), gen.Work},
		{"the prompt of another step", "plan", false, defaults["research"], strings.TrimSpace(defaults["research"]), gen.Work},
		{"an empty prompt", "plan", false, "", builtinText(t, "plan"), gen.Work},
		{"an empty prompt of a step without a built-in text", "check", false, "", "Use these skills when a plugin has them: windkraft-check.", gen.Work},
		{"a step skipped for people that is no triage", "check", true, "Look.", "Look.", gen.Judgment},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rules, steps, err := workflow.Load(shape1(t, tt.key, tt.skip, tt.prompt))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if want, _ := workflow.ReleaseRules(); rules != want {
				t.Error("an older shape takes the rules of the release")
			}
			a := steps[0].Agent
			if a.Instruction != tt.want {
				t.Errorf("instruction = %q, want %q", a.Instruction, tt.want)
			}
			if *a.ResultSchema != tt.wantSchema {
				t.Errorf("result schema = %s, want %s", *a.ResultSchema, tt.wantSchema)
			}
			if *a.TimeoutSeconds != 1800 || !*a.ReadOtherRepositories {
				t.Errorf("the other fields of the step changed: %+v", a)
			}
			raw, err := workflow.Marshal(rules, steps)
			if err != nil {
				t.Fatal(err)
			}
			if shape, _ := workflow.ShapeOf(raw); shape != workflow.CurrentShape {
				t.Errorf("shape = %d", shape)
			}
		})
	}
}

// shape2 builds a document of shape 2 with one agent step.
func shape2(t *testing.T, key string, skills []string, instruction string) []byte {
	t.Helper()
	step := map[string]any{
		"key": key, "name": key, "type": "agent",
		"agent":    map[string]any{"skills": skills, "instruction": instruction},
		"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
	}
	raw, err := json.Marshal(map[string]any{"shape": 2, "steps": []any{step}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestLoadConvertsShape2(t *testing.T) {
	t.Parallel()

	implement, review := builtinText(t, "implement"), builtinText(t, "review")
	long := strings.Repeat("x", 19000)
	tests := []struct {
		name        string
		skills      []string
		instruction string
		want        string
	}{
		{"the skill of the step", []string{"windkraft-implement"}, "", implement},
		{"two windkraft skills, the core and an own text", []string{"windkraft-core", "windkraft-implement", "windkraft-review"}, "Then stop.", implement + "\n\n" + review + "\n\nThen stop."},
		{"other skills", []string{"go", "nuxt"}, "Build it.", "Use these skills when a plugin has them: go, nuxt.\n\nBuild it."},
		{"the own text wins over the limit", []string{"windkraft-implement", "go"}, long, "Use these skills when a plugin has them: go.\n\n" + long},
		{"only an own text", nil, "Mine.", "Mine."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, steps, err := workflow.Load(shape2(t, "implement", tt.skills, tt.instruction))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := steps[0].Agent.Instruction; got != tt.want {
				t.Errorf("instruction = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadRefusesAnUnknownShape(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{`{"shape":0,"steps":[]}`, `{"shape":4,"steps":[]}`, `{"steps":[]}`} {
		if _, _, err := workflow.Load([]byte(raw)); err == nil {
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
	_, steps, err := workflow.Load(raw)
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
	if a.Instruction != "Review it my way." {
		t.Errorf("instruction = %v", a.Instruction)
	}
}
