// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// afterFirstStart runs change once, right after the first start of a run was sent: the
// tick has read everything and goes on with the next task.
func (e *schedEnv) afterFirstStart(change func()) {
	e.t.Helper()
	var once sync.Once
	e.hub.onStart = func() { once.Do(change) }
}

func (e *schedEnv) pauseScheduler(paused bool) {
	e.t.Helper()
	decode[gen.Scheduler](e.t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": paused}), http.StatusOK)
}

func (e *schedEnv) allowRunners(project uuid.UUID, runners ...uuid.UUID) {
	e.t.Helper()
	decode[gen.Project](e.t, e.do(http.MethodPatch, "/projects/"+project.String(), map[string]any{"runner_ids": runners}), http.StatusOK)
}

func TestAProjectRestrictionHoldsForTheNextTaskOfTheTick(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	first := e.runnerOf("r1", "a", 2, true)
	other := e.runnerOf("r2", "b", 1, true)
	one, two := e.started(project.Id), e.started(project.Id)
	e.afterFirstStart(func() { e.allowRunners(project.Id, other) })

	e.tick()
	if got := e.runnerOfTask(one.Id); got == nil || *got != first {
		t.Fatalf("the first task is on %v, want %v", got, first)
	}
	if got := e.runnerOfTask(two.Id); got != nil {
		t.Errorf("the second task was bound to %v in the same tick", *got)
	}
	e.tick()
	if got := e.runnerOfTask(two.Id); got == nil || *got != other {
		t.Errorf("the second task is on %v, want %v", got, other)
	}
}

func TestAProjectRestrictionHoldsForTheNextCheckOfTheTick(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	first := e.runnerOf("r1", "a", 1, true)
	other := e.runnerOf("r2", "b", 1, true)
	e.exec("UPDATE runners SET priority = 5 WHERE id = $1", first)
	check := e.unboundCheck(project.Id)
	e.started(project.Id)
	e.afterFirstStart(func() { e.allowRunners(project.Id, other) })

	e.tick()
	if got := e.runnerOfTask(check); got != nil {
		t.Errorf("the check was bound to %v in the same tick", *got)
	}
	e.tick()
	if got := e.runnerOfTask(check); got == nil || *got != other {
		t.Errorf("the check is on %v, want %v", got, other)
	}
}

// unboundCheck is a task that waits on its check step without a runner.
func (e *schedEnv) unboundCheck(project uuid.UUID) uuid.UUID {
	e.t.Helper()
	task := e.started(project)
	e.exec("UPDATE tasks SET step_key = 'ci', step_status = 'checking', pull_request_url = 'https://github.com/example/shop/pull/7' WHERE id = $1", task.Id)
	return task.Id
}

func TestAProjectRestrictionHoldsForTheNextOpinionOfTheTick(t *testing.T) {
	t.Parallel()
	e := newOpinionEnv(t, 4)
	other := e.runnerOf("r2", "work", 4, true)
	e.exec("UPDATE runners SET priority = 5 WHERE id = $1", e.runner)
	e.askModels("alpha", "beta")
	e.afterFirstStart(func() { e.allowRunners(e.project.Id, other) })
	e.runs(1)
	e.runs(1)
	if n := e.count("SELECT count(*) FROM sessions WHERE runner_id = '" + e.runner.String() + "'"); n != 1 {
		t.Errorf("%d runs on the excluded runner, want the first one alone", n)
	}
}

func TestAPauseDuringTheTickStopsTheNextStart(t *testing.T) {
	t.Parallel()
	t.Run("run", func(t *testing.T) {
		t.Parallel()
		e := newSchedEnv(t)
		project := e.project("shop", e.workflow("flow", "build").Id)
		e.runnerOf("r1", "a", 3, true)
		e.started(project.Id)
		e.started(project.Id)
		e.afterFirstStart(func() { e.pauseScheduler(true) })
		e.tick()
		if n := len(e.hub.started()); n != 1 {
			t.Fatalf("%d starts, want 1", n)
		}
		e.pauseScheduler(false)
		e.tick()
		if n := len(e.hub.started()); n != 2 {
			t.Errorf("%d starts after the resume, want 2", n)
		}
	})
	t.Run("opinion", func(t *testing.T) {
		t.Parallel()
		e := newOpinionEnv(t, 4)
		e.askModels("alpha", "beta")
		e.afterFirstStart(func() { e.pauseScheduler(true) })
		e.runs(1)
		e.pauseScheduler(false)
		e.runs(1)
	})
	t.Run("turn of the orchestrator", func(t *testing.T) {
		t.Parallel()
		e := newConversationEnv(t)
		e.say("Hello")
		e.started(e.project.Id)
		e.afterFirstStart(func() { e.pauseScheduler(true) })
		e.tick()
		if n := len(e.starts()); n != 0 {
			t.Fatalf("%d turns started, want 0", n)
		}
		e.pauseScheduler(false)
		e.turn()
	})
	t.Run("check", func(t *testing.T) {
		t.Parallel()
		e, project, _ := unsentCheck(t)
		e.started(project)
		e.afterFirstStart(func() { e.pauseScheduler(true) })
		e.tick()
		if n := len(e.hub.checks); n != 0 {
			t.Fatalf("%d checks sent, want 0", n)
		}
		e.pauseScheduler(false)
		e.tick()
		if n := len(e.hub.checks); n != 1 {
			t.Errorf("%d checks sent after the resume, want 1", n)
		}
	})
	t.Run("check of a paused runner", func(t *testing.T) {
		t.Parallel()
		e, project, runner := unsentCheck(t)
		e.runnerOf("r2", "b", 1, true)
		e.started(project)
		e.afterFirstStart(func() { e.switchRunner(runner, false) })
		e.tick()
		if n := len(e.hub.checks); n != 0 {
			t.Errorf("%d checks sent, want 0", n)
		}
	})
}

// unsentCheck is a project with a task whose check is open and was not sent.
func unsentCheck(t *testing.T) (*schedEnv, uuid.UUID, uuid.UUID) {
	t.Helper()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	runner := e.runnerOf("r1", "a", 1, true)
	_, start := e.running(project.Id)
	e.finishRun(start.RunID, prResult)
	return e, project.Id, runner
}

func TestAConnectionDuringAPauseSendsNoNewCheck(t *testing.T) {
	t.Parallel()
	e, _, runner := unsentCheck(t)
	e.pauseScheduler(true)
	e.tick()
	rec, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
	if err != nil || len(rec.ResendChecks) != 0 {
		t.Fatalf("resend = %+v, %v", rec.ResendChecks, err)
	}
	e.pauseScheduler(false)
	e.tick()
	if n := len(e.hub.checks); n != 1 {
		t.Fatalf("%d checks sent after the resume, want 1", n)
	}
	e.pauseScheduler(true)
	rec, err = e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
	if err != nil || len(rec.ResendChecks) != 1 {
		t.Errorf("a sent check is sent again during the pause: %+v, %v", rec.ResendChecks, err)
	}
}

// The runner connects again while its check is on the way over the old connection
// and not marked as sent yet. The new connection gets it.
func TestAConnectionWhileACheckIsSentGetsIt(t *testing.T) {
	t.Parallel()
	e, _, runner := unsentCheck(t)
	type answer struct {
		rec engine.Reconcile
		err error
	}
	answered := make(chan answer, 1)
	var once sync.Once
	e.hub.onCheck = func() {
		once.Do(func() {
			done := make(chan struct{})
			go func() {
				defer close(done)
				rec, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
				answered <- answer{rec, err}
			}()
			// It waits for the send, so give it time to get there.
			select {
			case <-done:
			case <-time.After(time.Second):
			}
		})
	}
	e.tick()
	if n := len(e.hub.checks); n != 1 {
		t.Fatalf("%d checks sent, want 1", n)
	}
	got := <-answered
	if got.err != nil || len(got.rec.ResendChecks) != 1 {
		t.Errorf("resend = %+v, %v, want the check that was on the way", got.rec.ResendChecks, got.err)
	}
}

func TestAChangedChoiceHoldsForTheNextTaskOfTheTick(t *testing.T) {
	t.Parallel()
	codex := &gen.RunChoice{Provider: gen.Codex}
	for name, change := range map[string]func(e *schedEnv, w uuid.UUID){
		"the step": func(e *schedEnv, w uuid.UUID) {
			e.put(w, func(b *gen.WorkflowReplace) { b.Steps[0].Agent.Run = codex })
		},
		"the step and its text": func(e *schedEnv, w uuid.UUID) {
			e.put(w, func(b *gen.WorkflowReplace) {
				b.Steps[0].Agent.Run, b.Steps[0].Agent.Instruction = codex, "Do it anew."
			})
		},
		"the default": func(e *schedEnv, _ uuid.UUID) { e.defaultRun(map[string]any{"provider": "codex"}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			e.defaultRun(map[string]any{"provider": "claude"})
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			e.runnerWith("host", true, capacity{"claude", "claude-a", 3}, capacity{"codex", "codex-a", 3})
			e.started(project.Id)
			e.started(project.Id)
			e.afterFirstStart(func() { change(e, w.Id) })
			e.tick()
			e.tick()
			if got := e.startedTypes(); !equal(got, []string{"claude", "codex"}) {
				t.Errorf("started on %v, want claude and then codex", got)
			}
			if n := e.count("SELECT count(*) FROM sessions"); n != 2 {
				t.Errorf("%d sessions, want 2", n)
			}
		})
	}
}

func TestPlacementFollowsTheRepositoryListOfARunner(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*schedEnv, gen.Project, uuid.UUID) {
		t.Helper()
		e := newSchedEnv(t)
		project := e.project("shop", e.checkFlow().Id)
		runner := e.runnerOf("r1", "a", 2, true)
		e.exec("UPDATE runners SET priority = 5 WHERE id = $1", runner)
		e.hub.allow(runner, "trusted/x")
		return e, project, runner
	}
	t.Run("a run waits and goes to a runner that allows it", func(t *testing.T) {
		t.Parallel()
		e, project, _ := setup(t)
		task := e.started(project.Id)
		e.tick()
		if n := len(e.hub.started()); n != 0 {
			t.Fatalf("%d starts on a runner that refuses the repository", n)
		}
		e.wantStays(task.Id, "new//", "active/waiting/no_runner*")
		other := e.runnerOf("r2", "b", 1, true)
		e.hub.allow(other, "example/shop")
		e.tick()
		if got := e.runnerOfTask(task.Id); got == nil || *got != other {
			t.Errorf("the task is on %v, want %v", got, other)
		}
	})
	t.Run("a runner of an earlier release", func(t *testing.T) {
		t.Parallel()
		e, project, runner := setup(t)
		e.hub.allow(runner)
		e.hub.reportsNoList(runner)
		e.started(project.Id)
		e.tick()
		if n := len(e.hub.started()); n != 1 {
			t.Errorf("%d starts, want 1", n)
		}
	})
	t.Run("a check", func(t *testing.T) {
		t.Parallel()
		e, project, _ := setup(t)
		check := e.unboundCheck(project.Id)
		e.tick()
		if got := e.runnerOfTask(check); got != nil {
			t.Fatalf("the check was bound to %v", *got)
		}
		other := e.runnerOf("r2", "b", 1, true)
		e.tick()
		if got := e.runnerOfTask(check); got == nil || *got != other {
			t.Errorf("the check is on %v, want %v", got, other)
		}
	})
	for state, moves := range map[string]bool{"succeeded": true, "failed": false} {
		t.Run("a bound task whose last run "+state, func(t *testing.T) {
			t.Parallel()
			e, project, runner := setup(t)
			other := e.runnerOf("r2", "b", 1, true)
			task := e.boundTask(project.Id, runner, state)
			e.exec("UPDATE runs SET started_at = created_at")
			e.tick()
			want, starts := runner, 0
			if moves {
				want, starts = other, 1
			}
			if got := e.runnerOfTask(task.Id); got == nil || *got != want || len(e.hub.started()) != starts {
				t.Errorf("the task is on %v with %d starts, want %v with %d", got, len(e.hub.started()), want, starts)
			}
		})
	}
}
