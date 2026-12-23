// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// released is the document a release wrote for a default workflow, with a model
// set on every agent step, as a person does, and change applied to the steps.
func released(t *testing.T, fixture string, change func(key string, step map[string]any)) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../workflow/testdata/releases/" + fixture + ".json") //nolint:gosec // A fixture of the tests.
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Shape int              `json:"shape"`
		Steps []map[string]any `json:"steps"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, step := range doc.Steps {
		key, _ := step["key"].(string)
		if agent, ok := step["agent"].(map[string]any); ok {
			agent["run"] = map[string]any{"provider": "claude", "model": "model-of-" + key}
			agent["fallbacks"] = []any{map[string]any{"provider": "codex"}}
		}
		if change != nil {
			change(key, step)
		}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// seedWorkflow stores a document of an earlier release and a project on it.
func (e *env) seedWorkflow(name string, document []byte) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), "INSERT INTO workflows (name, document) VALUES ($1, $2) RETURNING id", name, document).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	e.exec("INSERT INTO projects (name, repository_url, workflow_id) VALUES ($1, $2, $3)", "of "+name+id.String(), "https://github.com/example/"+id.String(), id)
	return id
}

func (e *env) projectsOf(workflowID uuid.UUID) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), "SELECT count(*) FROM projects WHERE workflow_id = $1", workflowID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func checkChoices(t *testing.T, w gen.Workflow) {
	t.Helper()
	for _, s := range w.Steps {
		if s.Agent == nil {
			continue
		}
		a := s.Agent
		if a.Run == nil || a.Run.Model == nil || *a.Run.Model != "model-of-"+s.Key || a.Fallbacks == nil || len(*a.Fallbacks) != 1 {
			t.Errorf("%s, step %s: run = %+v, fallbacks = %+v", w.Name, s.Key, a.Run, a.Fallbacks)
		}
	}
}

func TestUpgradeAdoptsAnUntouchedDefaultInPlace(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ fixture, name string }{
		{"v0.2.0-default", workflow.DefaultWorkflowName},
		{"v0.5.0-default", workflow.DefaultWorkflowName},
		{"v0.5.0-wait_for_merge", workflow.WaitForMergeWorkflowName},
		{"v0.8.0-default", workflow.DefaultWorkflowName},
		{"v0.8.0-wait_for_merge", workflow.WaitForMergeWorkflowName},
	} {
		t.Run(tt.fixture, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			id := e.seedWorkflow(tt.name, released(t, tt.fixture, nil))

			all := e.builtins()
			w := all[tt.name]
			if len(all) != 3 || w.Id != id || !w.BuiltIn || e.projectsOf(id) != 1 {
				t.Fatalf("workflows = %+v", all)
			}
			checkChoices(t, w)
			// What later releases added is there.
			for _, s := range w.Steps {
				if s.Key == "review" && (s.Agent.Independent == nil || !*s.Agent.Independent) {
					t.Error("review is not independent")
				}
				if s.Key == "open_pr" && len(s.Outcomes) != 2 {
					t.Errorf("open_pr outcomes = %+v", s.Outcomes)
				}
			}
		})
	}
}

func TestUpgradeKeepsOwnTextsAsThePreviousWorkflow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.seedWorkflow(workflow.DefaultWorkflowName, released(t, "v0.2.0-default", func(key string, step map[string]any) {
		if key == "implement" || key == "open_pr" {
			step["agent"].(map[string]any)["prompt"] = "My own text of " + key + "."
		}
	}))

	all := e.builtins()
	w, previous := all[workflow.DefaultWorkflowName], all["Default (previous)"]
	if len(all) != 4 || w.Id != id || !w.BuiltIn || previous.BuiltIn || e.projectsOf(id) != 1 || e.projectsOf(previous.Id) != 0 {
		t.Fatalf("workflows = %+v", all)
	}
	checkChoices(t, w)
	for _, s := range previous.Steps {
		if (s.Key == "implement" || s.Key == "open_pr") && s.Agent.Instruction != "My own text of "+s.Key+"." {
			t.Errorf("previous %s = %q", s.Key, s.Agent.Instruction)
		}
	}
	for _, s := range w.Steps {
		if s.Agent != nil && strings.Contains(s.Agent.Instruction, "My own text") {
			t.Errorf("the built-in workflow holds an own text in %s", s.Key)
		}
	}

	// A second start changes nothing.
	again := e.builtins()
	for name, before := range all {
		if again[name].Version != before.Version {
			t.Errorf("%s: version %d, then %d", name, before.Version, again[name].Version)
		}
	}
}

func TestUpgradeKeepsAChangedStructureAsItsOwn(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(string, map[string]any){
		"an outcome": func(key string, step map[string]any) {
			if key == "review" {
				step["outcomes"].([]any)[1].(map[string]any)["to"] = "canceled"
			}
		},
		"the timeout of a check": func(key string, step map[string]any) {
			if key == "ci" {
				step["check"].(map[string]any)["timeout_seconds"] = 3600
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			id := e.seedWorkflow(workflow.DefaultWorkflowName, released(t, "v0.8.0-default", change))

			all := e.builtins()
			own := all["Default (own)"]
			if len(all) != 4 || own.Id != id || own.BuiltIn || e.projectsOf(id) != 1 {
				t.Fatalf("workflows = %+v", all)
			}
			checkChoices(t, own)
			if b := all[workflow.DefaultWorkflowName]; !b.BuiltIn || b.Id == id {
				t.Errorf("built-in = %+v", b)
			}
		})
	}
}

func TestUpgradeAdoptsADefaultWithOwnTimeLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	own := map[string]int{"plan": 1800, "implement": 14400}
	id := e.seedWorkflow(workflow.DefaultWorkflowName, released(t, "v0.2.0-default", func(key string, step map[string]any) {
		if limit, ok := own[key]; ok {
			step["agent"].(map[string]any)["timeout_seconds"] = limit
		}
	}))

	all := e.builtins()
	w := all[workflow.DefaultWorkflowName]
	if len(all) != 3 || w.Id != id || !w.BuiltIn {
		t.Fatalf("workflows = %+v", all)
	}
	// An own limit stays, a step on the default of the contract takes the one of the release.
	want := map[string]int{"plan": 1800, "implement": 14400, "review": 7200, "security": 3600}
	for _, s := range w.Steps {
		if limit, ok := want[s.Key]; ok && *s.Agent.TimeoutSeconds != limit {
			t.Errorf("%s: timeout = %d, want %d", s.Key, *s.Agent.TimeoutSeconds, limit)
		}
	}
}

func TestUpgradeGivesStepsWithSkillsTheTextOfTheRelease(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	doc := `{"shape":2,"steps":[{"key":"a","name":"A","type":"agent","agent":{"skills":["windkraft-plan","go"],"instruction":"Mine."},
		"outcomes":[{"key":"ok","to":"next"}]}]}`
	id := e.seedWorkflow("team", []byte(doc))
	queue := `[{"key":"q","name":"Q","type":"queue","outcomes":[{"key":"go","to":"next"}]}]`
	e.exec(`INSERT INTO workflows (name, document) VALUES ('old', '{"shape":1,"steps":` + queue + `}')`)

	all := e.builtins()
	team := all["team"]
	got := team.Steps[0].Agent.Instruction
	if team.Id != id || team.BuiltIn || !strings.Contains(got, "# ") && !strings.Contains(got, "plan") ||
		!strings.HasSuffix(got, "Use these skills when a plugin has them: go.\n\nMine.") {
		t.Errorf("team = %q", got)
	}
	var shapes int
	if err := e.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM workflows WHERE document IS NOT NULL) + (SELECT count(*) FROM workflow_revisions WHERE document->>'shape' <> '3')`).Scan(&shapes); err != nil || shapes != 0 {
		t.Errorf("%d documents of an older shape are left, %v", shapes, err)
	}
}

func TestUpgradeAdoptsTheOldestOfSeveral(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.seedWorkflow(workflow.DefaultWorkflowName, released(t, "v0.8.0-default", nil))
	second := e.seedWorkflow(workflow.DefaultWorkflowName, released(t, "v0.8.0-default", nil))

	all := e.builtins()
	if all[workflow.DefaultWorkflowName].Id != first || all["Default (own)"].Id != second {
		t.Errorf("workflows = %+v", all)
	}
}

func TestTwoServersThatStartAtOnceInstallOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.seedWorkflow(workflow.DefaultWorkflowName, released(t, "v0.2.0-default", func(key string, step map[string]any) {
		if key == "implement" {
			step["agent"].(map[string]any)["prompt"] = "Mine."
		}
	}))
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := workflow.Install(t.Context(), e.pool, slog.New(slog.DiscardHandler), "dev"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	all := e.workflows()
	if len(all) != 4 || all[workflow.DefaultWorkflowName].Id != id {
		t.Errorf("workflows = %+v", all)
	}
}

// Builds of main after 0.8 stored shape 3 with the limits of their release
// beside the steps.
func TestUpgradeKeepsAnOwnTimeLimitOfAStoredBuiltIn(t *testing.T) {
	t.Parallel()
	releases, err := workflow.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	b := releases[0]
	shipped := map[string]int{}
	steps := workflow.Normalize(b.Steps)
	for i, s := range steps {
		if s.Agent == nil {
			continue
		}
		a, limit := *s.Agent, 3600
		shipped[s.Key] = limit
		if s.Key == "plan" {
			limit = 1800
		}
		a.TimeoutSeconds = &limit
		steps[i].Agent = &a
	}
	raw, err := workflow.Marshal(b.Rules, steps)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["release_timeouts"] = shipped
	if raw, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	id := e.seedWorkflow(b.Name, raw)
	e.exec("UPDATE workflows SET builtin = $1 WHERE id = $2", b.Key, id)

	w := e.builtins()[b.Name]
	// The own limit stays, any other follows the release.
	want := map[string]int{"plan": 1800, "implement": 10800}
	for _, s := range w.Steps {
		if limit, ok := want[s.Key]; ok && *s.Agent.TimeoutSeconds != limit {
			t.Errorf("%s: timeout = %d, want %d", s.Key, *s.Agent.TimeoutSeconds, limit)
		}
	}
	var revisions int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM workflow_revisions WHERE workflow_id = $1", id).Scan(&revisions); err != nil || revisions != 1 || w.Id != id {
		t.Errorf("revisions = %d, id = %s, %v", revisions, w.Id, err)
	}
}

func TestUpgradeRenamesAWorkflowOfAPersonNamedConcept(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	own := e.workflow(workflow.ConceptWorkflowName, "write")

	all := e.builtins()
	concept, renamed := all[workflow.ConceptWorkflowName], all["Concept (own)"]
	if !concept.BuiltIn || concept.Id == own.Id || renamed.Id != own.Id || renamed.BuiltIn {
		t.Errorf("workflows = %+v", all)
	}
}

// A release before person_only stored its texts without the setting.
func TestUpgradeGivesNoNewRevisionForTheNewSetting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.builtins()
	e.exec(`UPDATE workflow_revisions r SET document = jsonb_set(r.document, '{steps}', (
			SELECT jsonb_agg(s #- '{human,person_only}' ORDER BY n)
			FROM jsonb_array_elements(r.document -> 'steps') WITH ORDINALITY AS a(s, n)))
		FROM workflows w WHERE w.id = r.workflow_id AND w.builtin <> 'concept'`)

	e.builtins()
	if n := e.count(`SELECT count(*) FROM workflow_revisions r JOIN workflows w ON w.id = r.workflow_id
		WHERE w.builtin <> 'concept' AND r.number > 1`); n != 0 {
		t.Errorf("%d new revisions of Default and Wait for merge", n)
	}
}
