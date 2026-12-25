// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// apiHub is the hub of the runner handlers: it records what they drop.
type apiHub struct {
	*fakeHub
	dropRecorder
}

// Connected is the list of the fake hub, not the one of the recorder.
func (h *apiHub) Connected() []engine.ConnectedRunner { return h.fakeHub.Connected() }

func (*apiHub) RunnerMetrics(uuid.UUID) (runnerhub.RunnerMetrics, bool) {
	return runnerhub.RunnerMetrics{}, false
}

func newDeleteEnv(t *testing.T) (*schedEnv, *apiHub) {
	t.Helper()
	hub, clk := newFakeHub(), newClock()
	api := &apiHub{fakeHub: hub}
	return &schedEnv{env: newEnvOptions(t, hub, clk.Now, nil, nil, httpserver.WithRunnerHub(api)), hub: hub, clock: clk}, api
}

func runnerPath(id uuid.UUID) string { return "/runners/" + id.String() }

// disable switches a runner off and keeps the rest.
func (e *schedEnv) disable(id uuid.UUID) {
	e.t.Helper()
	e.exec("UPDATE runners SET enabled = false WHERE id = $1", id)
}

func (e *schedEnv) deleteRunner(id uuid.UUID) {
	e.t.Helper()
	e.disable(id)
	rec := e.do(http.MethodDelete, runnerPath(id)+"?discard_unpushed=true", nil)
	if rec.Code != http.StatusNoContent {
		e.t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
}

func (e *schedEnv) projectWith(name string, workflow uuid.UUID, runners ...uuid.UUID) gen.Project {
	e.t.Helper()
	return decode[gen.Project](e.t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": name, "repository_url": "https://github.com/example/" + name, "workflow_id": workflow,
		"private": true, "runner_ids": runners,
	}), http.StatusCreated)
}

func TestDeletedRunnerLeavesItsHistory(t *testing.T) {
	t.Parallel()
	e, hub := newDeleteEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	old := e.runnerOf("workstation", "personal", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.starts[0].RunID, okResult("ok"))
	// A second runner may have the same name.
	twin := e.runnerOf("workstation", "other", 1, false)
	oldHash := e.storedHash(old)

	e.deleteRunner(old)

	if !slices.Equal(hub.dropped, []uuid.UUID{old}) {
		t.Errorf("dropped = %v", hub.dropped)
	}
	if e.count("SELECT count(*) FROM runners WHERE id = $1 AND token_hash <> $2 AND deleted_at IS NOT NULL AND name = 'workstation'", old, oldHash) != 1 ||
		e.count("SELECT count(*) FROM runners WHERE token_hash = $1", oldHash) != 0 || token.Equal("", e.storedHash(old)) {
		t.Error("the row, its name or its token is wrong")
	}
	list := decode[gen.RunnerList](t, e.do(http.MethodGet, "/runners", nil), http.StatusOK)
	if len(list.Items) != 1 || list.Items[0].Id != twin {
		t.Errorf("runners = %+v", list.Items)
	}
	expectProblem(t, e.do(http.MethodGet, runnerPath(old), nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodDelete, runnerPath(old), nil), http.StatusNotFound, gen.NotFound)

	sessions := decode[gen.SessionList](t, e.do(http.MethodGet, "/sessions?runner_id="+old.String(), nil), http.StatusOK)
	if len(sessions.Items) != 1 || sessions.Items[0].RunnerName != "workstation" || !sessions.Items[0].Ended || len(sessions.Items[0].Runs) != 1 {
		t.Errorf("sessions = %+v", sessions.Items)
	}
	if other := decode[gen.SessionList](t, e.do(http.MethodGet, "/sessions?runner_id="+twin.String(), nil), http.StatusOK); len(other.Items) != 0 {
		t.Errorf("the twin has the history: %+v", other.Items)
	}
	// The finished task keeps its runner as history.
	got := e.getTask(task.Id)
	if got.State != "done" || got.RunnerId == nil || *got.RunnerId != old || got.RunnerName == nil || *got.RunnerName != "workstation" {
		t.Errorf("task = %+v", got)
	}

	// Nothing writes to a deleted runner any more.
	expectProblem(t, e.do(http.MethodPut, runnerPath(old), runnerBody("again")), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodPost, runnerPath(old)+"/rotate-token", nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodPut, "/provider-accounts/personal/runners/"+old.String(), nil), http.StatusNotFound, gen.NotFound)
	p := expectProblem(t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": "blog", "repository_url": "https://github.com/example/blog", "workflow_id": w.Id, "runner_ids": []uuid.UUID{old},
	}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "runner_ids[0]", gen.UnknownRunner)

	// Its account has no runner any more and can be removed.
	if rec := e.do(http.MethodDelete, "/provider-accounts/personal", nil); rec.Code != http.StatusNoContent {
		t.Errorf("remove the account = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDeletedRunnerKeepsItsUsage(t *testing.T) {
	t.Parallel()
	e, _ := newDeleteEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("workstation", "personal", 1, false)
	end := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	e.endedRunWithCost(runner, e.doneTask(project.Id), end, 2_500_000)
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "personal", "monthly_usd": 100}}), http.StatusOK)

	series := "/usage/series?bucket=1h&group_by=provider&from=" + end.Format(time.RFC3339) + "&to=" + end.Add(time.Hour).Format(time.RFC3339)
	read := func() []any {
		t.Helper()
		var out []any
		for _, group := range []string{"", "?group_by=account", "?group_by=provider", "?group_by=task"} {
			rep := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage"+group, nil), http.StatusOK)
			if len(rep.Rows) != 1 || rep.Totals.CostUsd != 2.5 {
				t.Fatalf("usage%s = %+v", group, rep)
			}
			out = append(out, rep.Rows, rep.Totals)
		}
		ser := decode[gen.UsageSeries](t, e.do(http.MethodGet, series, nil), http.StatusOK)
		budgets := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK)
		if len(ser.Points) != 1 || len(budgets) != 1 {
			t.Fatalf("series = %+v, budgets = %+v", ser, budgets)
		}
		return append(out, ser.Points, ser.Totals, budgets[0].SpentUsd)
	}
	before := read()
	e.deleteRunner(runner)
	if after := read(); !reflect.DeepEqual(before, after) {
		t.Errorf("usage changed with the delete:\n%+v\n%+v", before, after)
	}
}

func TestDeleteRunnerRefusals(t *testing.T) {
	t.Parallel()
	e, hub := newDeleteEnv(t)
	w := e.workflow("flow", "build")
	runner := e.runnerOf("r1", "personal", 1, true)
	other := e.runnerOf("r2", "other", 1, false)

	refused := func(want string) {
		t.Helper()
		p := expectProblem(t, e.do(http.MethodDelete, runnerPath(runner)+"?discard_unpushed=true", nil), http.StatusConflict, gen.InvalidState)
		if p.Detail == nil || !strings.Contains(*p.Detail, want) {
			t.Errorf("refusal = %+v, want %q", p, want)
		}
	}
	expectProblem(t, e.do(http.MethodDelete, runnerPath(uuid.New()), nil), http.StatusNotFound, gen.NotFound)
	refused("Pause it first")
	e.disable(runner)

	e.liveRun(runner)
	refused("starting or running")
	e.exec("UPDATE runs SET state = 'succeeded', ended_at = now()")

	active := e.projectWith("active-shop", w.Id, runner)
	archived := e.projectWith("archived-shop", w.Id, runner)
	e.exec("UPDATE projects SET archived = true WHERE id = $1", archived.Id)
	e.projectWith("both", w.Id, runner, other)
	refused("active-shop, archived-shop.")
	e.exec("INSERT INTO project_runners (project_id, runner_id) VALUES ($1, $2)", active.Id, other)
	refused("archived-shop.")
	e.exec("INSERT INTO project_runners (project_id, runner_id) VALUES ($1, $2)", archived.Id, other)

	if len(hub.dropped) != 0 {
		t.Errorf("a refusal dropped %v", hub.dropped)
	}
	if rec := e.do(http.MethodDelete, runnerPath(runner), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if n := e.count("SELECT count(*) FROM project_runners WHERE runner_id = $1", runner); n != 0 {
		t.Errorf("%d rows of projects stay", n)
	}
}

func TestDeleteRunnerReleasesItsTasks(t *testing.T) {
	t.Parallel()
	e, _ := newDeleteEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "claude-sonnet", 4, false)

	released := e.boundTask(project.Id, runner, "succeeded")
	failed := e.boundTask(project.Id, runner, "failed")
	backlog := e.boundTask(project.Id, runner, "")
	e.apply(backlog.Id, engine.Command{Kind: engine.CmdDefer})
	stuck := e.boundTask(project.Id, runner, "")
	e.apply(stuck.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonRunFailed})
	e.disable(runner)

	p := expectProblem(t, e.do(http.MethodDelete, runnerPath(runner), nil), http.StatusConflict, gen.CommitsMayBeLost)
	if p.Tasks == nil || len(*p.Tasks) != 1 || (*p.Tasks)[0].Id != failed.Id || (*p.Tasks)[0].Number != failed.Number || (*p.Tasks)[0].Title != "task" {
		t.Fatalf("problem = %+v", p)
	}
	if id := e.runnerOfTask(released.Id); id == nil {
		t.Fatal("the refusal released a task")
	}

	e.deleteRunner(runner)
	for name, want := range map[string]struct {
		task  gen.Task
		state string
	}{
		"released": {released, "active"}, "failed": {failed, "needs_attention"},
		"backlog": {backlog, "backlog"}, "needs attention": {stuck, "needs_attention"},
	} {
		got := e.getTask(want.task.Id)
		if string(got.State) != want.state || got.RunnerId != nil {
			t.Errorf("%s: %s on %v", name, got.State, got.RunnerId)
		}
	}
	if got := e.getTask(failed.Id); got.AttentionReason == nil || *got.AttentionReason != "runner_lost" || !strings.Contains(*got.AttentionDetail, "deleted") {
		t.Errorf("failed = %+v", got)
	}

	// The scheduler places the released task, and the retried one, on another runner.
	next := e.runnerOf("r2", "other", 4, true)
	e.apply(failed.Id, engine.Command{Kind: engine.CmdRetry})
	e.tick()
	for _, task := range []gen.Task{released, failed} {
		if id := e.runnerOfTask(task.Id); id == nil || *id != next {
			t.Errorf("task %d is on %v", task.Number, id)
		}
	}
	// A rebind to the deleted runner is refused.
	rec := e.do(http.MethodPost, "/tasks/"+stuck.Id.String()+"/rebind", map[string]any{"runner_id": runner})
	expectField(t, expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed), "runner_id", gen.UnknownRunner)
}

func TestTwoDeletesNeverEmptyTheListOfAProject(t *testing.T) {
	t.Parallel()
	e, _ := newDeleteEnv(t)
	w := e.workflow("flow", "build")
	for range 5 {
		a, b := e.runnerOf("a", "personal", 1, false), e.runnerOf("b", "personal", 1, false)
		project := e.projectWith("shop-"+uuid.NewString(), w.Id, a, b)
		e.disable(a)
		e.disable(b)
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, id := range []uuid.UUID{a, b} {
			wg.Go(func() { codes[i] = e.do(http.MethodDelete, runnerPath(id), nil).Code })
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{http.StatusNoContent, http.StatusConflict}) {
			t.Fatalf("codes = %v", codes)
		}
		if n := e.count("SELECT count(*) FROM project_runners WHERE project_id = $1", project.Id); n != 1 {
			t.Fatalf("the list holds %d runners", n)
		}
	}
}

// The tick read the runners before one of them was deleted: it starts no run there.
func TestStaleTickStartsNoRunOnADeletedRunner(t *testing.T) {
	t.Parallel()
	e, _ := newDeleteEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runners := []uuid.UUID{e.runnerOf("r1", "personal", 1, true), e.runnerOf("r2", "personal", 1, true)}
	e.started(project.Id)
	e.started(project.Id)
	var deleted uuid.UUID
	var once sync.Once
	e.hub.onStart = func() {
		once.Do(func() {
			// The first run is committed: the runner without a run is the other one.
			for _, id := range runners {
				if e.count("SELECT count(*) FROM sessions WHERE runner_id = $1", id) == 0 {
					deleted = id
					e.deleteRunner(id)
				}
			}
		})
	}
	e.tick()
	if deleted == uuid.Nil || len(e.hub.starts) != 1 {
		t.Fatalf("deleted %v, started %d", deleted, len(e.hub.starts))
	}
	if n := e.count("SELECT count(*) FROM sessions WHERE runner_id = $1", deleted); n != 0 {
		t.Errorf("%d sessions on the deleted runner", n)
	}
}

// A task that still points to a deleted runner, for example after a rebind at
// the same moment, loses it with the next tick.
func TestTickReleasesATaskOfADeletedRunner(t *testing.T) {
	t.Parallel()
	e, _ := newDeleteEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "personal", 1, false)
	e.deleteRunner(runner)
	task := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, task.Id)
	e.tick()
	if id := e.runnerOfTask(task.Id); id != nil {
		t.Errorf("the task is still on %v", id)
	}
}
