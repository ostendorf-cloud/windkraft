// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// refuseRepository is the refusal of a runner whose check of the repository failed.
func (e *schedEnv) refuseRepository(runner, run uuid.UUID) {
	e.t.Helper()
	ok, err := e.svc.Reports().RunRefused(e.t.Context(), runner, run, engine.Refusal{Reason: "mise install failed", Repository: true})
	if err != nil || !ok {
		e.t.Fatalf("RunRefused = %v, %v", ok, err)
	}
}

func (e *schedEnv) waitsFor(task uuid.UUID) string {
	e.t.Helper()
	var reason string
	if err := e.pool.QueryRow(e.t.Context(), "SELECT coalesce(reason, '') FROM task_stays WHERE task_id = $1 AND ended_at IS NULL", task).Scan(&reason); err != nil {
		e.t.Fatal(err)
	}
	return reason
}

// allStarts are the runs the hub got.
func (e *schedEnv) allStarts() []engine.RunStart {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	return slices.Clone(e.hub.starts)
}

// startedTasks are the tasks of the runs the hub got after the first n.
func (e *schedEnv) startedTasks(n int) []uuid.UUID {
	var out []uuid.UUID
	for _, s := range e.allStarts()[n:] {
		out = append(out, s.TaskID)
	}
	return out
}

func TestAFailedRepositoryHoldsOffOnlyItsProject(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	broken, other := e.project("shop", w.Id), e.project("site", w.Id)
	runner := e.runnerOf("r1", "a", 4, true)
	first := e.started(broken.Id)
	e.tickOnly()
	e.refuseRepository(runner, e.hub.lastStart(t).RunID)

	if reason, until := e.refusedOf(runner); reason != nil || until != nil {
		t.Errorf("the runner is held off: %v until %v", reason, until)
	}
	// The API shows the project with the reason and the end.
	for _, got := range []gen.Runner{
		decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runner.String(), nil), http.StatusOK),
		decode[gen.RunnerList](t, e.do(http.MethodGet, "/runners", nil), http.StatusOK).Items[0],
	} {
		if got.Refused != nil || got.RefusedProjects == nil || len(*got.RefusedProjects) != 1 {
			t.Fatalf("refused = %+v, projects = %+v", got.Refused, got.RefusedProjects)
		}
		p := (*got.RefusedProjects)[0]
		if p.ProjectId != broken.Id || p.ProjectName != "shop" || p.Reason != "mise install failed" || p.Until.Sub(e.clock.Now().Add(engine.RefusalHoldOff)).Abs() > time.Millisecond {
			t.Errorf("project = %+v", p)
		}
	}

	// In the next tick the other project goes on, the refused one waits.
	second := e.started(other.Id)
	before := len(e.allStarts())
	e.tickOnly()
	if got := e.startedTasks(before); !slices.Equal(got, []uuid.UUID{second.Id}) {
		t.Fatalf("started tasks = %v, want only %v", got, second.Id)
	}
	if got := e.waitsFor(first.Id); got != "runner_refused" {
		t.Errorf("the task of the refused project waits for %q", got)
	}

	before = len(e.allStarts())
	e.clock.Advance(engine.RefusalHoldOff - time.Minute)
	e.tickOnly()
	if got := e.startedTasks(before); slices.Contains(got, first.Id) {
		t.Fatal("the task started during the hold-off")
	}
	e.clock.Advance(2 * time.Minute)
	e.tickOnly()
	if got := e.startedTasks(before); !slices.Contains(got, first.Id) {
		t.Errorf("started after the hold-off = %v, want %v", got, first.Id)
	}

	// The API drops an entry whose time has passed.
	e.exec("UPDATE runner_project_refusals SET refused_until = now() - interval '1 second'")
	got := decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runner.String(), nil), http.StatusOK)
	if got.RefusedProjects != nil {
		t.Errorf("ended refusals still show: %+v", *got.RefusedProjects)
	}
}

func TestAHeldOffProjectGoesToAnotherRunnerUnlessItRanBefore(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	broken := e.runnerOf("broken", "a", 4, true)

	// A task that ran before stays on its runner.
	ran := e.started(project.Id)
	e.tick()
	one := 1
	if err := e.run(engine.RunFinished{ExitCode: &one}, e.hub.lastStart(t).RunID); err != nil {
		t.Fatal(err)
	}
	e.tickOnly()
	e.refuseRepository(broken, e.hub.lastStart(t).RunID)
	healthy := e.runnerOf("healthy", "b", 4, true)
	before := len(e.allStarts())
	e.tickOnly()
	if got := e.startedTasks(before); len(got) != 0 {
		t.Fatalf("started %v: the workspace of the task is on the other runner", got)
	}
	if got := e.waitsFor(ran.Id); got != "runner_refused" {
		t.Errorf("the task waits for %q", got)
	}

	// One that never ran goes to the other runner.
	e.exec("UPDATE runner_project_refusals SET refused_until = $1", e.clock.Now())
	e.exec("UPDATE runners SET enabled = false WHERE id = $1", healthy)
	fresh := e.started(project.Id)
	e.tickOnly()
	var run uuid.UUID
	for _, s := range e.allStarts() {
		if s.TaskID == fresh.Id {
			run = s.RunID
		}
	}
	e.refuseRepository(broken, run)
	e.exec("UPDATE runners SET enabled = true WHERE id = $1", healthy)
	before = len(e.allStarts())
	e.tickOnly()
	if got := e.startedTasks(before); !slices.Equal(got, []uuid.UUID{fresh.Id}) {
		t.Fatalf("started tasks = %v, want %v", got, fresh.Id)
	}
	var bound uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", fresh.Id).Scan(&bound); err != nil || bound != healthy {
		t.Errorf("task bound to %v, want %v (%v)", bound, healthy, err)
	}
}

func TestAFailedRepositoryOfAnOpinionRunHoldsOffItsProject(t *testing.T) {
	t.Parallel()
	e := newOpinionEnv(t, 4)
	e.askModels("alpha", "beta")
	e.tickOnly()
	for _, s := range e.allStarts() {
		e.refuseRepository(e.runner, s.RunID)
	}

	if reason, until := e.refusedOf(e.runner); reason != nil || until != nil {
		t.Errorf("the runner is held off: %v until %v", reason, until)
	}
	var project uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT project_id FROM runner_project_refusals WHERE runner_id = $1", e.runner).Scan(&project); err != nil || project != e.project.Id {
		t.Fatalf("held off project = %v, %v", project, err)
	}
	before := len(e.allStarts())
	e.tickOnly()
	if n := len(e.allStarts()); n != before {
		t.Fatalf("%d runs started during the hold-off", n-before)
	}
	e.clock.Advance(engine.RefusalHoldOff + time.Minute)
	e.exec("UPDATE runners SET last_seen_at = $1", e.clock.Now())
	e.tickOnly()
	if n := len(e.allStarts()); n != before+2 {
		t.Errorf("%d runs started after the hold-off, want 2", n-before)
	}
}

// refuseOnFirstStart refuses the repository while the tick that read no refusal
// still starts runs.
func (e *schedEnv) refuseOnFirstStart(runner uuid.UUID) {
	e.hub.onStart = func() {
		e.hub.onStart = nil
		var run uuid.UUID
		if err := e.pool.QueryRow(e.t.Context(), "SELECT id FROM runs WHERE state = 'starting'").Scan(&run); err != nil {
			e.t.Fatal(err)
		}
		e.refuseRepository(runner, run)
	}
}

func TestARepositoryRefusalDuringATickStartsNoSecondRun(t *testing.T) {
	t.Parallel()
	t.Run("task runs", func(t *testing.T) {
		t.Parallel()
		e := newSchedEnv(t)
		project := e.project("shop", e.workflow("flow", "build").Id)
		runner := e.runnerOf("r1", "a", 4, true)
		e.started(project.Id)
		e.started(project.Id)
		e.refuseOnFirstStart(runner)
		e.tickOnly()
		if n := len(e.allStarts()); n != 1 {
			t.Errorf("runs started = %d, want only the refused one", n)
		}
	})
	t.Run("opinion runs", func(t *testing.T) {
		t.Parallel()
		e := newOpinionEnv(t, 4)
		e.askModels("alpha", "beta")
		e.refuseOnFirstStart(e.runner)
		e.tickOnly()
		if n := len(e.allStarts()); n != 1 {
			t.Errorf("runs started = %d, want only the refused one", n)
		}
	})
}
