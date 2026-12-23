// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func (e *schedEnv) setPriority(runner uuid.UUID, priority int) {
	e.t.Helper()
	e.exec("UPDATE runners SET priority = $1 WHERE id = $2", priority, runner)
}

// rankedRunners makes two runners of one program. Everything but the runner priority speaks for
// the first: more quota left, the earlier account name and more free slots.
func (e *schedEnv) rankedRunners() (favored, other uuid.UUID) {
	e.t.Helper()
	favored = e.runnerWith("favored", true, capacity{"claude", "claude-a", 3})
	other = e.runnerWith("other", true, capacity{"claude", "claude-b", 1})
	e.quota("claude-a", 90)
	e.quota("claude-b", 30)
	return favored, other
}

func (e *schedEnv) expectStartOn(project uuid.UUID, want uuid.UUID) {
	e.t.Helper()
	task := e.started(project)
	e.tick()
	if got := e.runnerOfTask(task.Id); got == nil || *got != want {
		e.t.Errorf("the task is on %v, want %v", got, want)
	}
}

func TestTheRunnerPriorityComesBeforeTheQuota(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	_, strong := e.rankedRunners()
	e.setPriority(strong, 10)

	e.expectStartOn(project.Id, strong)
}

func TestANegativeRunnerPriorityComesAfterZero(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	favored, other := e.rankedRunners()
	e.setPriority(favored, -1)

	e.expectStartOn(project.Id, other)
}

func TestAStrongRunnerThatCannotTakeTheRunIsPassedOver(t *testing.T) {
	t.Parallel()
	for name, unusable := range map[string]func(e *schedEnv, project, strong uuid.UUID){
		// Its only slot is taken by the task that starts first.
		"full": func(e *schedEnv, project, strong uuid.UUID) { e.expectStartOn(project, strong) },
		"disabled": func(e *schedEnv, _, strong uuid.UUID) {
			e.exec("UPDATE runners SET enabled = false WHERE id = $1", strong)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			project := e.project("shop", e.workflow("flow", "build").Id)
			weak, strong := e.rankedRunners()
			e.setPriority(strong, 10)
			unusable(e, project.Id, strong)

			e.expectStartOn(project.Id, weak)
		})
	}
}

func TestTheChoiceOfTheStepWinsOverTheRunnerPriority(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	steps := []map[string]any{choiceStep("build", map[string]any{"provider": "codex"}, map[string]any{"provider": "claude"})}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	strong := e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	first := e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.setPriority(strong, 100)
	e.setPriority(first, -100)

	e.expectStartOn(project.Id, first)
}

func TestTheRunnerPriorityPullsNoBoundTaskOver(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	first := e.runnerOf("r1", "a", 1, true)
	task := e.boundTask(project.Id, first, "succeeded")
	e.setPriority(e.runnerOf("r2", "b", 1, true), 10)

	e.tick()
	if got := e.runnerOfTask(task.Id); got == nil || *got != first {
		t.Errorf("the task is on %v, want it to stay on %v", got, first)
	}
	if got := e.hub.started(); len(got) != 1 {
		t.Errorf("starts = %v, want one", got)
	}
}

func TestACheckWithoutARunnerTakesTheHighestRunnerPriority(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	steps := []map[string]any{
		agentStep("build"),
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci"},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
		},
	}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	ids := []uuid.UUID{e.runnerOf("r1", "a", 1, true), e.runnerOf("r2", "b", 1, true)}
	// Without the priority the lower ID takes the check, so the higher one gets it.
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	e.setPriority(ids[1], 1)
	task := e.started(project.Id)
	e.exec("UPDATE tasks SET step_key = 'ci', step_status = 'checking', runner_id = NULL WHERE id = $1", task.Id)

	e.tick()
	if got := e.runnerOfTask(task.Id); got == nil || *got != ids[1] {
		t.Errorf("the check is on %v, want %v (the other runner is %v)", got, ids[1], ids[0])
	}
}

func TestTheAPIStoresTheRunnerPriority(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	plain := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody("plain")), http.StatusCreated)
	if plain.Runner.Priority != 0 {
		t.Errorf("priority without the field = %d, want 0", plain.Runner.Priority)
	}
	with := func(priority any) map[string]any {
		body := maps.Clone(runnerBody("strong"))
		body["priority"] = priority
		return body
	}
	created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", with(100)), http.StatusCreated)
	path := "/runners/" + created.Runner.Id.String()
	if created.Runner.Priority != 100 {
		t.Errorf("created priority = %d, want 100", created.Runner.Priority)
	}
	for _, want := range []int{-100, 0, 7} {
		if got := decode[gen.Runner](t, e.do(http.MethodPut, path, with(want)), http.StatusOK); got.Priority != want {
			t.Errorf("replaced priority = %d, want %d", got.Priority, want)
		}
	}
	// A client that does not know the field resets nothing.
	if got := decode[gen.Runner](t, e.do(http.MethodPut, path, runnerBody("strong")), http.StatusOK); got.Priority != 7 {
		t.Errorf("priority after a replace without it = %d, want 7", got.Priority)
	}
	list := decode[gen.RunnerList](t, e.do(http.MethodGet, "/runners", nil), http.StatusOK)
	if len(list.Items) != 2 || list.Items[1].Priority != 7 {
		t.Errorf("list = %+v", list.Items)
	}
	for _, bad := range []any{101, -101, 1.5} {
		expectProblem(t, e.do(http.MethodPost, "/runners", with(bad)), http.StatusBadRequest, gen.ValidationFailed)
		expectProblem(t, e.do(http.MethodPut, path, with(bad)), http.StatusBadRequest, gen.ValidationFailed)
	}
}
