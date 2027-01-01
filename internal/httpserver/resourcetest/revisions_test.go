// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// put saves a change of a workflow as it stands now.
func (e *env) put(id uuid.UUID, change func(*gen.WorkflowReplace)) gen.Workflow {
	e.t.Helper()
	w := decode[gen.Workflow](e.t, e.do(http.MethodGet, "/workflows/"+id.String(), nil), http.StatusOK)
	body := replaceBody(w)
	change(&body)
	return decode[gen.Workflow](e.t, e.do(http.MethodPut, "/workflows/"+id.String(), body), http.StatusOK)
}

// revisions returns the stored documents of a workflow in order.
func (e *env) revisions(id uuid.UUID) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), "SELECT document::text FROM workflow_revisions WHERE workflow_id = $1 ORDER BY number", id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var doc string
		if err := rows.Scan(&doc); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, doc)
	}
	return out
}

// pinned returns the number of the revision a task is pinned to, 0 for none.
func (e *env) pinned(task uuid.UUID) int {
	e.t.Helper()
	var n int
	err := e.pool.QueryRow(e.t.Context(), `SELECT COALESCE(r.number, 0) FROM tasks t
		LEFT JOIN workflow_revisions r ON r.id = t.workflow_revision_id WHERE t.id = $1`, task).Scan(&n)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

// twoSteps is a project on a workflow of the agent steps build and second.
func (e *schedEnv) twoSteps() (gen.Workflow, gen.Project) {
	e.t.Helper()
	w := e.workflow("flow", "build", "second")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 4, true)
	return w, project
}

func TestASaveOfATextAddsARevisionAndASaveOfRunSettingsNone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.workflow("flow", "build")
	first := e.revisions(w.Id)

	limit := 1800
	got := e.put(w.Id, func(b *gen.WorkflowReplace) {
		b.Steps[0].Agent.Run = &gen.RunChoice{Provider: gen.Codex}
		b.Steps[0].Agent.TimeoutSeconds = &limit
		b.Name = "renamed"
	})
	if n := len(e.revisions(w.Id)); len(first) != 1 || n != 1 || got.Version != w.Version+1 {
		t.Fatalf("revisions = %d, version %d", n, got.Version)
	}

	got = e.put(w.Id, func(b *gen.WorkflowReplace) { b.Steps[0].Agent.Instruction = "New." })
	all := e.revisions(w.Id)
	if len(all) != 2 || all[0] != first[0] || !strings.Contains(all[1], "New.") {
		t.Fatalf("revisions = %q", all)
	}
	if strings.Contains(all[1], "codex") || strings.Contains(all[1], "timeout_seconds") {
		t.Errorf("a revision holds run settings: %s", all[1])
	}
	a := got.Steps[0].Agent
	if a.Run == nil || a.Run.Provider != gen.Codex || *a.TimeoutSeconds != limit {
		t.Errorf("run settings = %+v", a)
	}
}

func TestAStartedTaskKeepsItsRevision(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(e *schedEnv, w gen.Workflow, project gen.Project){
		"after a save": func(e *schedEnv, w gen.Workflow, _ gen.Project) {
			e.put(w.Id, func(b *gen.WorkflowReplace) {
				rules := "New rules."
				b.Rules = &rules
				b.Steps = b.Steps[:1]
				b.Steps[0].Agent.Instruction = "Do it anew."
				b.Steps[0].Outcomes = []gen.Outcome{{Key: "other", To: "done"}}
			})
		},
		"after the project switched": func(e *schedEnv, _ gen.Workflow, project gen.Project) {
			other := e.workflow("other", "lint")
			decode[gen.Project](e.t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"workflow_id": other.Id}), http.StatusOK)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w, project := e.twoSteps()
			task, start := e.running(project.Id)
			change(e, w, project)
			if got := e.getTask(task.Id); got.State != gen.TaskState("active") || e.pinned(task.Id) != 1 {
				t.Fatalf("task = %+v", got)
			}

			e.finishRun(start.RunID, okResult("ok"))
			e.tick()
			next := e.hub.lastStart(t)
			if next.StepKey != "second" || !strings.Contains(next.Brief, "# Instruction\nDo it.") || strings.Contains(next.Brief, "New rules.") {
				t.Errorf("next run = %s: %s", next.StepKey, next.Brief)
			}

			// A new task takes what is new.
			_, fresh := e.running(project.Id)
			if strings.Contains(fresh.Brief, "# Instruction\nDo it.") && fresh.StepKey == "build" {
				t.Errorf("a new task has the old text: %s", fresh.Brief)
			}
		})
	}
}

func TestAStartedTaskKeepsItsRevisionAcrossARelease(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	builtin := e.builtins()[workflow.DefaultWorkflowName]
	// The row of an earlier release with another text.
	e.editRevision(builtin.Id, `jsonb_set(document, '{rules}', '"Old rules."')`)
	project := e.project("shop", builtin.Id)
	task := e.newTask(project.Id, "old")
	var revision uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT revision_id FROM workflows WHERE id = $1", builtin.Id).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	e.exec("UPDATE tasks SET workflow_revision_id = $1 WHERE id = $2", revision, task.Id)

	got := e.builtins()[workflow.DefaultWorkflowName]
	if len(e.revisions(builtin.Id)) != 2 || got.Rules != builtin.Rules || e.pinned(task.Id) != 1 {
		t.Errorf("revisions = %d, pin %d", len(e.revisions(builtin.Id)), e.pinned(task.Id))
	}
}

func TestRunSettingsReachAPinnedTask(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w, project := e.twoSteps()
	_, start := e.running(project.Id)

	// Set after the pin, on a step the newest revision then loses.
	limit := 900
	e.put(w.Id, func(b *gen.WorkflowReplace) {
		b.Steps[1].Agent.TimeoutSeconds = &limit
		b.Steps[1].Agent.Run = &gen.RunChoice{Provider: gen.Claude, Model: ptr("opus")}
	})
	e.put(w.Id, func(b *gen.WorkflowReplace) { b.Steps = b.Steps[:1] })
	e.finishRun(start.RunID, okResult("ok"))
	e.tick()
	next := e.hub.lastStart(t)
	if next.StepKey != "second" || next.TimeoutSeconds != limit || next.Model != "opus" {
		t.Errorf("next run = %s, timeout %d, model %q", next.StepKey, next.TimeoutSeconds, next.Model)
	}
}

func TestASaveBeforeTheFirstRunCanRemoveTheEntryStep(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	_, project := e.taskFlow()
	task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "At the queue", "entry_step_key": "ready"}), http.StatusCreated)
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.put(project.WorkflowId, func(b *gen.WorkflowReplace) {
		b.Steps = slices.DeleteFunc(b.Steps, func(s gen.Step) bool { return s.Key == "ready" })
	})
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("step_missing") || e.pinned(task.Id) != 0 {
		t.Errorf("task = %+v", got)
	}
}

func TestTheBoardShowsATaskOnAStepOnlyAnOlderRevisionHas(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w, project := e.twoSteps()
	task, start := e.running(project.Id)
	e.finishRun(start.RunID, okResult("ok"))
	e.put(w.Id, func(b *gen.WorkflowReplace) { b.Steps = b.Steps[:1] })

	board := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board", nil), http.StatusOK)
	i := slices.IndexFunc(board.Columns, func(c gen.BoardColumn) bool { return c.Key == "second" })
	if i < 0 {
		t.Fatalf("columns = %+v", board.Columns)
	}
	c := board.Columns[i]
	if c.Name == nil || *c.Name != "SECOND" || c.Count != 1 || len(c.Tasks) != 1 || c.Tasks[0].Id != task.Id || board.Columns[i-1].Key != "build" {
		t.Errorf("column = %+v", c)
	}

	// A search keeps the column, so the match is on the board and not hidden.
	found := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board?q="+strconv.Itoa(task.Number), nil), http.StatusOK)
	i = slices.IndexFunc(found.Columns, func(c gen.BoardColumn) bool { return c.Key == "second" })
	if i < 0 || found.Columns[i].Count != 1 || len(found.Columns[i].Tasks) != 1 || found.HiddenMatches == nil || *found.HiddenMatches != 0 {
		t.Errorf("board with a search = %+v, hidden %v", found.Columns, found.HiddenMatches)
	}
}

func TestUpgradeWritesOneRevisionAndPinsTheStartedTasks(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"v0.2.0-default", "v0.5.0-default", "v0.8.0-default"} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			id := e.seedWorkflow(workflow.DefaultWorkflowName, released(t, fixture, func(key string, step map[string]any) {
				if key == "implement" {
					step["agent"].(map[string]any)["timeout_seconds"] = 14400
				}
			}))
			var project uuid.UUID
			if err := e.pool.QueryRow(t.Context(), "SELECT id FROM projects WHERE workflow_id = $1", id).Scan(&project); err != nil {
				t.Fatal(err)
			}
			started := e.task(project, "needs_attention", "implement")
			waiting := e.task(project, "new", "")
			runner := e.runnerOf("r1", "personal", 1, true)
			e.exec(`WITH s AS (INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, thinking)
				VALUES ($1, 'implement', 'Implement', $2, 'personal', 'claude', '', '') RETURNING id)
				INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'lost', now() FROM s`, started, runner)

			w := e.builtins()[workflow.DefaultWorkflowName]
			if w.Id != id || len(e.revisions(id)) != 1 || !strings.Contains(e.revisions(id)[0], `"shape": 3`) {
				t.Fatalf("workflow = %v, revisions %d", w.Id, len(e.revisions(id)))
			}
			for _, s := range w.Steps {
				if s.Key == "implement" && *s.Agent.TimeoutSeconds != 14400 {
					t.Errorf("own time limit = %d", *s.Agent.TimeoutSeconds)
				}
			}
			if e.pinned(started) != 1 || e.pinned(waiting) != 0 {
				t.Errorf("pins = %d, %d", e.pinned(started), e.pinned(waiting))
			}
			if err := workflow.Install(t.Context(), e.pool, slog.New(slog.DiscardHandler), "dev"); err != nil {
				t.Fatal(err)
			}
			if again := e.workflows()[workflow.DefaultWorkflowName]; again.Version != w.Version || len(e.revisions(id)) != 1 {
				t.Errorf("a second start changed something: version %d, then %d", w.Version, again.Version)
			}
		})
	}
}

func TestPublicationIsRevisionContent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.workflow("publish", "open_pr")
	updated := e.put(w.Id, func(b *gen.WorkflowReplace) { b.Steps[0].Agent.RunnerPublication = new(false) })
	docs := e.revisions(w.Id)
	if updated.Revision != w.Revision+1 || len(docs) != 2 || strings.Contains(docs[0], "runner_publication") || !strings.Contains(docs[1], `"runner_publication": false`) {
		t.Fatalf("opt-out changed the wrong revision: %v", docs)
	}
}
