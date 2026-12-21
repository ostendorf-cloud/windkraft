// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func TestStartConvertsStoredWorkflowsOfShape1(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	raw, err := os.ReadFile("../../workflow/testdata/shape1_default_prompts.json")
	if err != nil {
		t.Fatal(err)
	}
	var defaults map[string]string
	if err := json.Unmarshal(raw, &defaults); err != nil {
		t.Fatal(err)
	}
	step := func(key string, skip bool, prompt string) map[string]any {
		return map[string]any{
			"key": key, "name": key, "type": "agent", "skip_for_user_tasks": skip,
			"agent":    map[string]any{"agent_profile": "claude-sonnet", "prompt": prompt},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
		}
	}
	old, err := json.Marshal(map[string]any{"shape": 1, "steps": []any{
		step("triage", true, defaults["triage"]), step("plan", false, defaults["plan"]), step("mine", false, "Do it my way."),
	}})
	if err != nil {
		t.Fatal(err)
	}
	e.exec("INSERT INTO workflows (name, document) VALUES ('old', $1)", old)

	logger := slog.New(slog.DiscardHandler)
	if err := workflow.ConvertStoredWorkflows(t.Context(), e.pool, logger); err != nil {
		t.Fatalf("ConvertStoredWorkflows: %v", err)
	}

	var stored []byte
	var version int
	if err := e.pool.QueryRow(t.Context(), "SELECT document, version FROM workflows WHERE name = 'old'").Scan(&stored, &version); err != nil {
		t.Fatal(err)
	}
	if shape, err := workflow.ShapeOf(stored); err != nil || shape != workflow.CurrentShape {
		t.Fatalf("shape = %d, %v", shape, err)
	}
	// No copy of a default prompt and no prompt field is left in the database.
	if strings.Contains(string(stored), `"prompt"`) || strings.Contains(string(stored), defaults["plan"][:60]) {
		t.Errorf("the document still holds a prompt: %s", stored)
	}
	steps, err := workflow.Load(stored)
	if err != nil {
		t.Fatal(err)
	}
	if got := *steps[0].Agent.Skills; len(got) != 1 || got[0] != "windkraft-triage" || string(*steps[0].Agent.ResultSchema) != "judgment" {
		t.Errorf("triage = %+v", steps[0].Agent)
	}
	if got := *steps[1].Agent.Skills; len(got) != 1 || got[0] != "windkraft-plan" || steps[1].Agent.Instruction != nil {
		t.Errorf("plan = %+v", steps[1].Agent)
	}
	if got := steps[2].Agent; len(*got.Skills) != 0 || got.Instruction == nil || *got.Instruction != "Do it my way." {
		t.Errorf("mine = %+v", got)
	}

	// A second start changes nothing.
	if err := workflow.ConvertStoredWorkflows(t.Context(), e.pool, logger); err != nil {
		t.Fatal(err)
	}
	var again int
	if err := e.pool.QueryRow(t.Context(), "SELECT version FROM workflows WHERE name = 'old'").Scan(&again); err != nil || again != version {
		t.Errorf("version %d, then %d, %v", version, again, err)
	}
}

func TestStartLeavesANewerWorkflowAlone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	queue := `[{"key":"q","name":"Q","type":"queue","outcomes":[{"key":"go","to":"next"}]}]`
	e.exec(`INSERT INTO workflows (name, document) VALUES ('future', '{"shape":9,"steps":` + queue + `}')`)
	e.exec(`INSERT INTO workflows (name, document) VALUES ('old', '{"shape":1,"steps":` + queue + `}')`)
	if err := workflow.ConvertStoredWorkflows(t.Context(), e.pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("a newer document is left alone: %v", err)
	}
	var shape1, future int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE document->>'shape' = '1'), count(*) FILTER (WHERE document->>'shape' = '9') FROM workflows`).Scan(&shape1, &future); err != nil || shape1 != 0 || future != 1 {
		t.Errorf("%d documents of shape 1 and %d of shape 9 are left, %v", shape1, future, err)
	}
}
