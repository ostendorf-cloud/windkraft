// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// gated is a project with research, a queue step and build, and a second
// project whose one task is done by the result of a run.
type gated struct {
	*schedEnv
	project, other gen.Project
}

func gatedSteps() []map[string]any {
	return []map[string]any{
		agentStep("research"),
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		agentStep("build"),
	}
}

func newGated(t *testing.T) *gated {
	t.Helper()
	return gatedOn(t, newSchedEnv(t))
}

func gatedOn(t *testing.T, e *schedEnv) *gated {
	t.Helper()
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "gated", "steps": gatedSteps()}), http.StatusCreated)
	// The dependency is finished by the last queue step, which leaves at once.
	end := []map[string]any{
		{"key": "hold", "name": "Hold", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		agentStep("make"),
	}
	o := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "other", "steps": end}), http.StatusCreated)
	return &gated{schedEnv: e, project: e.project("shop", w.Id), other: e.project("lib", o.Id)}
}

// dependency creates a task in the backlog of the other project.
func (g *gated) dependency(title string) gen.Task {
	g.t.Helper()
	return decode[gen.Task](g.t, g.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": g.other.Id, "title": title, "state": "backlog",
	}), http.StatusCreated)
}

// waiting creates a task of the gated project that waits for the others and
// enters at the queue step.
func (g *gated) waiting(title string, on ...gen.Task) gen.Task {
	g.t.Helper()
	ids := make([]uuid.UUID, 0, len(on))
	for _, t := range on {
		ids = append(ids, t.Id)
	}
	return decode[gen.Task](g.t, g.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": g.project.Id, "title": title, "blocked_by": ids, "entry_step_key": "ready",
	}), http.StatusCreated)
}

// complete sets a task to done without a run.
func (g *gated) complete(t gen.Task) {
	g.t.Helper()
	g.exec("UPDATE tasks SET state = 'done', state_changed_at = $2 WHERE id = $1", t.Id, g.clock.Now())
}

func (g *gated) ticks() {
	g.t.Helper()
	for range 3 {
		g.tick()
	}
}

func (g *gated) link(task, on uuid.UUID) {
	g.t.Helper()
	ids := []uuid.UUID{}
	for _, d := range g.getTask(task).BlockedBy {
		ids = append(ids, d.Id)
	}
	ids = append(ids, on)
	decode[gen.Task](g.t, g.do(http.MethodPatch, "/tasks/"+task.String(), map[string]any{"blocked_by": ids}), http.StatusOK)
}

func (g *gated) onQueue(t gen.Task) {
	g.t.Helper()
	got := g.getTask(t.Id)
	if got.State != gen.TaskState("active") || stepOf(got) != "ready" || got.StepStatus == nil || *got.StepStatus != "waiting" {
		g.t.Fatalf("task %q = %s on %q, want held on ready", got.Title, got.State, stepOf(got))
	}
}

func (g *gated) runs(t gen.Task, step string) {
	g.t.Helper()
	got := g.getTask(t.Id)
	if got.State != gen.TaskState("active") || stepOf(got) != step || got.StepStatus == nil || *got.StepStatus != "running" {
		g.t.Fatalf("task %q = %s on %q, want running on %q", got.Title, got.State, stepOf(got), step)
	}
}

func TestSchedulerHoldsATaskUntilItsDependenciesAreDone(t *testing.T) {
	t.Parallel()
	for name, finish := range map[string]func(g *gated, dep gen.Task){
		"a run ends it": func(g *gated, dep gen.Task) {
			decode[gen.Task](g.t, g.do(http.MethodPost, "/tasks/"+dep.Id.String()+"/activate", nil), http.StatusOK)
			g.ticks()
			g.finishRun(g.hub.lastStart(g.t).RunID, okResult("ok"))
		},
		"a person moves it past the last step": func(g *gated, dep gen.Task) {
			g.exec("UPDATE tasks SET state = 'needs_attention', attention_reason = 'stopped', step_key = 'make' WHERE id = $1", dep.Id)
			decode[gen.Task](g.t, g.do(http.MethodPost, "/tasks/"+dep.Id.String()+"/move", map[string]any{"step_key": "make"}), http.StatusOK)
			g.ticks()
			g.finishRun(g.hub.lastStart(g.t).RunID, okResult("ok"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newGated(t)
			g.runnerOf("r1", "a", 1, true)
			dep := g.dependency("the library")
			held := g.waiting("held", dep)
			behind := g.waiting("behind it")

			// The held task takes no slot: the one behind it gets it.
			g.ticks()
			g.onQueue(held)
			g.runs(behind, "build")
			if got := g.getTask(held.Id); !slices.Contains(got.Actions, gen.StartAnyway) {
				t.Errorf("actions = %v", got.Actions)
			}
			g.finishRun(g.hub.lastStart(t).RunID, okResult("ok"))

			finish(g, dep)
			if st := g.getTask(dep.Id).State; st != "done" {
				t.Fatalf("the dependency is %s", st)
			}
			g.ticks()
			g.runs(held, "build")
		})
	}
}

func TestSchedulerCanceledDependencyNeedsAPerson(t *testing.T) {
	t.Parallel()
	for name, act := range map[string]func(g *gated, held gen.Task){
		"remove and retry": func(g *gated, held gen.Task) {
			decode[gen.Task](g.t, g.do(http.MethodPatch, "/tasks/"+held.Id.String(), map[string]any{"blocked_by": []uuid.UUID{}}), http.StatusOK)
			decode[gen.Task](g.t, g.do(http.MethodPost, "/tasks/"+held.Id.String()+"/retry", nil), http.StatusOK)
		},
		"start anyway": func(g *gated, held gen.Task) {
			decode[gen.Task](g.t, g.do(http.MethodPost, "/tasks/"+held.Id.String()+"/start-anyway", nil), http.StatusOK)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newGated(t)
			g.runnerOf("r1", "a", 1, true)
			dep := g.dependency("dropped")
			held := g.waiting("held", dep)
			g.ticks()
			// A dependency in the backlog holds the task.
			g.onQueue(held)

			decode[gen.Task](t, g.do(http.MethodPost, "/tasks/"+dep.Id.String()+"/cancel", nil), http.StatusOK)
			g.tick()
			got := g.getTask(held.Id)
			want := "#" + strconv.Itoa(dep.Number) + " was canceled."
			if got.State != "needs_attention" || got.AttentionReason == nil || *got.AttentionReason != "dependency_canceled" ||
				got.AttentionDetail == nil || *got.AttentionDetail != want {
				t.Fatalf("task = %s %v %v", got.State, got.AttentionReason, got.AttentionDetail)
			}
			act(g, held)
			g.ticks()
			g.runs(held, "build")
		})
	}
}

func TestSchedulerStartAnywayKeepsTheLinkAndANewOneHoldsAgain(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	g.runnerOf("r1", "a", 1, true)
	first, second := g.dependency("first"), g.dependency("second")
	held := g.waiting("held", first)
	g.ticks()
	out := decode[gen.Task](t, g.do(http.MethodPost, "/tasks/"+held.Id.String()+"/start-anyway", nil), http.StatusOK)
	if len(out.BlockedBy) != 1 || !out.BlockedBy[0].Waived {
		t.Fatalf("blocked_by = %+v", out.BlockedBy)
	}
	g.ticks()
	g.runs(held, "build")

	// A person moves the task back to the queue: only the new link holds it.
	g.apply(held.Id, engine.Command{Kind: engine.CmdAttention, Reason: "stopped"})
	g.link(held.Id, second.Id)
	decode[gen.Task](t, g.do(http.MethodPost, "/tasks/"+held.Id.String()+"/move", map[string]any{"step_key": "ready"}), http.StatusOK)
	g.ticks()
	g.onQueue(held)
}

func TestSchedulerGateIsTheQueueStep(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	g.runnerOf("r1", "a", 1, true)
	dep := g.dependency("open")
	task := decode[gen.Task](t, g.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": g.project.Id, "title": "plans while it waits", "blocked_by": []uuid.UUID{dep.Id},
	}), http.StatusCreated)
	g.ticks()
	g.runs(task, "research")
	g.finishRun(g.hub.lastStart(t).RunID, okResult("ok"))
	g.ticks()
	g.onQueue(task)

	// A person who moves the task straight past the gate passes it.
	g.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "stopped"})
	decode[gen.Task](t, g.do(http.MethodPost, "/tasks/"+task.Id.String()+"/move", map[string]any{"step_key": "build"}), http.StatusOK)
	g.ticks()
	g.runs(task, "build")
}

func TestSchedulerReleasesAHeldTaskOfAGoneRunner(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	runner := g.runnerOf("r1", "a", 1, true)
	held := g.waiting("held", g.dependency("open"))
	g.ticks()
	g.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, held.Id)
	g.disableRunner(runner)
	g.tick()
	g.onQueue(held)
	if g.runnerOfTask(held.Id) != nil || g.releasedNotes(held.Id) != 1 {
		t.Errorf("runner = %v, notes = %d", g.runnerOfTask(held.Id), g.releasedNotes(held.Id))
	}
}

func TestHeldTasksRaiseNoAlarmAndCountFromTheirRelease(t *testing.T) {
	t.Parallel()
	a := newAlarmEnv(t, time.Hour)
	g := gatedOn(t, a.schedEnv)
	g.runnerOf("r1", "a", 0, true)
	dep := g.dependency("open")
	held := g.waiting("held", dep)
	// The times of the database follow the clock of the test.
	g.exec("UPDATE tasks SET step_entered_at = $2 WHERE id = $1", held.Id, g.clock.Now())
	g.tick()
	g.exec("UPDATE tasks SET step_entered_at = $2 WHERE id = $1", held.Id, g.clock.Now())
	g.clock.Advance(3 * time.Hour)
	g.tick()
	a.expect()
	if n := decode[gen.Scheduler](t, g.do(http.MethodGet, "/scheduler", nil), http.StatusOK).Waiting; n != 0 {
		t.Errorf("waiting = %d, want 0", n)
	}

	g.complete(dep)
	g.tick()
	a.expect()
	if n := decode[gen.Scheduler](t, g.do(http.MethodGet, "/scheduler", nil), http.StatusOK).Waiting; n != 1 {
		t.Errorf("waiting = %d, want 1", n)
	}
	g.clock.Advance(2 * time.Hour)
	g.tick()
	a.expect("task_waiting_too_long/firing")
	if msg := a.alerts.all()[0].Message; !strings.Contains(msg, "2h0m") {
		t.Errorf("message = %q, the wait must count from the release", msg)
	}
}

// A held task waits for a task, not for a runner: a runner that is not ready
// shows on it only after the dependency is done.
func TestAHeldTaskNamesNoRunnerThatIsNotReady(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	runner := g.runnerOf("r1", "a", 1, true)
	g.exec("UPDATE runners SET not_ready_cause = 'login', not_ready_reason = 'r', not_ready_since = now() WHERE id = $1", runner)
	dep := g.dependency("library")
	task := g.waiting("app", dep)
	g.tick()
	if got := g.getTask(task.Id); len(got.RunnersNotReady) != 0 {
		t.Errorf("a held task names runners: %+v", got.RunnersNotReady)
	}
	g.complete(dep)
	if got := g.getTask(task.Id); len(got.RunnersNotReady) != 1 {
		t.Errorf("a free task names no runner: %+v", got.RunnersNotReady)
	}
}

// A task that is not held waits for a runner while a dependency is open. A
// change of that dependency does not restart its wait.
func TestAnOpenDependencyDoesNotRestartTheWait(t *testing.T) {
	t.Parallel()
	a := newAlarmEnv(t, time.Hour)
	g := gatedOn(t, a.schedEnv)
	g.runnerOf("r1", "a", 0, true)
	dep := g.dependency("open")
	task := g.started(g.project.Id)
	g.link(task.Id, dep.Id)
	g.exec("UPDATE tasks SET step_entered_at = $2 WHERE id = $1", task.Id, g.clock.Now())
	g.clock.Advance(2 * time.Hour)
	g.tick()
	a.expect("task_waiting_too_long/firing")

	g.exec("UPDATE tasks SET state_changed_at = $2 WHERE id = $1", dep.Id, g.clock.Now())
	g.tick()
	g.clock.Advance(2 * time.Hour)
	g.tick()
	a.expect("task_waiting_too_long/firing")
}

// The history names the dependency as the reason of a held task, also after the
// task waited for something else.
func TestHistoryNamesTheDependencyAsTheReasonOfAWait(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	g.runnerOf("r1", "a", 0, true)
	dep := g.dependency("library")
	task := g.waiting("app")
	g.tick()
	g.wantStays(task.Id, "new//", "active/waiting/no_runner*")

	g.link(task.Id, dep.Id)
	g.tick()
	g.wantStays(task.Id, "new//", "active/waiting/no_runner", "active/waiting/dependency*")

	g.complete(dep)
	g.tick()
	g.wantStays(task.Id, "new//", "active/waiting/no_runner", "active/waiting/dependency", "active/waiting/no_runner*")
}

func TestDependencyLinks(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	a, b, c := g.dependency("a"), g.waiting("b"), g.waiting("c")
	patch := func(task gen.Task, on ...uuid.UUID) *gen.Problem {
		t.Helper()
		if on == nil {
			on = []uuid.UUID{}
		}
		rec := g.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"blocked_by": on})
		if rec.Code == http.StatusOK {
			return nil
		}
		p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
		return &p
	}
	refused := func(p *gen.Problem, code gen.FieldErrorCode, detail string) {
		t.Helper()
		if p == nil {
			t.Fatalf("want %s", code)
		}
		expectField(t, *p, "blocked_by", code)
		if detail != "" && (p.Errors == nil || (*p.Errors)[0].Detail == nil || *(*p.Errors)[0].Detail != detail) {
			t.Errorf("problem = %+v, want the detail %q", p.Errors, detail)
		}
	}
	n := func(t gen.Task) string { return "#" + strconv.Itoa(t.Number) }

	refused(patch(b, b.Id), gen.DependencyCycle, n(b)+" → "+n(b))
	if p := patch(b, a.Id); p != nil {
		t.Fatalf("link across projects: %+v", p)
	}
	refused(patch(a, b.Id), gen.DependencyCycle, n(a)+" → "+n(b)+" → "+n(a))
	if p := patch(c, b.Id); p != nil {
		t.Fatalf("patch: %+v", p)
	}
	refused(patch(a, c.Id), gen.DependencyCycle, n(a)+" → "+n(c)+" → "+n(b)+" → "+n(a))
	refused(patch(c, b.Id, uuid.New()), gen.UnknownTask, "")
	gone := g.dependency("gone")
	decode[gen.Task](t, g.do(http.MethodPost, "/tasks/"+gone.Id.String()+"/cancel", nil), http.StatusOK)
	refused(patch(c, gone.Id), gen.TaskCanceled, n(gone))

	// Both directions and the chain behind the direct links.
	got := g.getTask(c.Id)
	if len(got.BlockedBy) != 1 || got.BlockedBy[0].Id != b.Id || got.BlockedBy[0].CreatedBy != "user" ||
		len(got.BlockedByIndirect) != 1 || got.BlockedByIndirect[0].Id != a.Id {
		t.Errorf("blocked_by = %+v, indirect = %+v", got.BlockedBy, got.BlockedByIndirect)
	}
	if blocking := g.getTask(b.Id).Blocking; len(blocking) != 1 || blocking[0].Id != c.Id {
		t.Errorf("blocking = %+v", blocking)
	}

	// A replaced list keeps the author and the waiver of a link that stays.
	g.exec("UPDATE task_dependencies SET created_by = 'agent', waived_at = now() WHERE task_id = $1", c.Id)
	d := g.dependency("d")
	if p := patch(c, b.Id, d.Id); p != nil {
		t.Fatalf("patch: %+v", p)
	}
	links := g.getTask(c.Id).BlockedBy
	if len(links) != 2 || !links[0].Waived && !links[1].Waived {
		t.Fatalf("blocked_by = %+v", links)
	}
	for _, l := range links {
		if (l.Id == b.Id) != (l.Waived && l.CreatedBy == "agent") {
			t.Errorf("link = %+v", l)
		}
	}
	// Without the field the links stay.
	decode[gen.Task](t, g.do(http.MethodPatch, "/tasks/"+c.Id.String(), map[string]any{"title": "new"}), http.StatusOK)
	if links := g.getTask(c.Id).BlockedBy; len(links) != 2 {
		t.Errorf("blocked_by = %+v", links)
	}
}

func TestCrossingDependencyChangesMakeNoCycle(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	for range 10 {
		a, b := g.waiting("a"), g.waiting("b")
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i, pair := range [][2]gen.Task{{a, b}, {b, a}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = g.do(http.MethodPatch, "/tasks/"+pair[0].Id.String(), map[string]any{"blocked_by": []uuid.UUID{pair[1].Id}}).Code
			}()
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{http.StatusOK, http.StatusBadRequest}) {
			t.Fatalf("codes = %v, want one link and one refused cycle", codes)
		}
	}
}

func TestEveryTaskSummaryShowsItsDependencies(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	dep := g.dependency("library")
	task := decode[gen.Task](t, g.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": g.project.Id, "title": "Use the library", "blocked_by": []uuid.UUID{dep.Id}, "target_release": "next",
	}), http.StatusCreated)
	check := func(where string, list []gen.TaskSummary) {
		t.Helper()
		i := slices.IndexFunc(list, func(s gen.TaskSummary) bool { return s.Id == task.Id })
		if i < 0 {
			t.Fatalf("%s: the task is missing", where)
		}
		if got := list[i].BlockedBy; len(got) != 1 || got[0].Number != dep.Number {
			t.Errorf("%s: blocked_by = %+v", where, got)
		}
	}
	check("list", decode[gen.TaskList](t, g.do(http.MethodGet, "/tasks", nil), http.StatusOK).Items)
	board := decode[gen.Board](t, g.do(http.MethodGet, "/projects/"+g.project.Id.String()+"/board", nil), http.StatusOK)
	var onBoard []gen.TaskSummary
	for _, c := range board.Columns {
		onBoard = append(onBoard, c.Tasks...)
	}
	check("board", onBoard)
	const words = "?q=use+library"
	check("search", decode[gen.TaskList](t, g.do(http.MethodGet, "/tasks"+words, nil), http.StatusOK).Items)
	found := decode[gen.Board](t, g.do(http.MethodGet, "/projects/"+g.project.Id.String()+"/board"+words, nil), http.StatusOK)
	var onFound []gen.TaskSummary
	for _, c := range found.Columns {
		onFound = append(onFound, c.Tasks...)
	}
	check("board with a search", onFound)
	release := decode[gen.ReleaseDetail](t, g.do(http.MethodGet, "/projects/"+g.project.Id.String()+"/releases/next", nil), http.StatusOK)
	check("release", slices.Concat(release.Groups.NotStarted, release.Groups.Waiting))
	target := decode[gen.TargetReleaseResult](t, g.do(http.MethodPost, "/tasks/target-release",
		map[string]any{"task_ids": []uuid.UUID{task.Id}, "target_release": "next"}), http.StatusOK)
	check("target release", target.Items)

	g.exec("UPDATE tasks SET state = 'needs_attention', attention_reason = 'stopped' WHERE id = $1", task.Id)
	var inbox []gen.TaskSummary
	for _, i := range decode[gen.InboxList](t, g.do(http.MethodGet, "/inbox", nil), http.StatusOK).Items {
		inbox = append(inbox, *i.Task)
	}
	check("inbox", inbox)
	g.complete(task)
	var done []gen.TaskSummary
	for _, i := range decode[gen.InboxDoneList](t, g.do(http.MethodGet, "/inbox/done", nil), http.StatusOK).Items {
		done = append(done, i.Task)
	}
	check("finished tasks", done)

	for q, want := range map[string]int{"#" + strconv.Itoa(dep.Number): 1, strconv.Itoa(dep.Number): 1, "LIBR": 2, "nothing": 0} {
		got := decode[gen.TaskList](t, g.do(http.MethodGet, "/tasks?q="+strings.ReplaceAll(q, "#", "%23"), nil), http.StatusOK)
		if len(got.Items) != want {
			t.Errorf("q=%s: %d tasks, want %d", q, len(got.Items), want)
		}
	}
}

func TestAgentResultDependencies(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"ok", "blocked"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			g := newGated(t)
			g.runnerOf("r1", "a", 1, true)
			dep := g.dependency("library")
			gone := g.dependency("gone")
			decode[gen.Task](t, g.do(http.MethodPost, "/tasks/"+gone.Id.String()+"/cancel", nil), http.StatusOK)
			task := g.started(g.project.Id)
			g.tick()
			me, other := strconv.Itoa(task.Number), strconv.Itoa(dep.Number)
			result := `{"outcome":"` + outcome + `","comment":"Done.",` +
				`"blocked_by":[` + other + `,` + me + `,999999,` + strconv.Itoa(gone.Number) + `],` +
				`"new_tasks":[{"title":"first","blocked_by":[` + me + `]},{"title":"second","blocked_by_new":[0,7]}]}`
			g.finishRun(g.hub.lastStart(t).RunID, result)

			got := g.getTask(task.Id)
			if outcome == "blocked" {
				if len(got.BlockedBy)+len(got.Blocking) != 0 {
					t.Errorf("a blocked result linked: %+v %+v", got.BlockedBy, got.Blocking)
				}
				return
			}
			if len(got.BlockedBy) != 1 || got.BlockedBy[0].Id != dep.Id || got.BlockedBy[0].CreatedBy != "agent" {
				t.Errorf("blocked_by = %+v", got.BlockedBy)
			}
			if len(got.Blocking) != 1 || got.Blocking[0].Title != "first" {
				t.Fatalf("blocking = %+v", got.Blocking)
			}
			second := g.getTask(got.Blocking[0].Id).Blocking
			if len(second) != 1 || second[0].Title != "second" {
				t.Errorf("blocking of first = %+v", second)
			}
			var ignored int
			if err := g.pool.QueryRow(t.Context(), "SELECT count(*) FROM comments WHERE code = $1", engine.CodeDependencyIgnored).Scan(&ignored); err != nil || ignored != 4 {
				t.Errorf("ignored notes = %d, %v, want the cycle, the unknown number, the canceled task and the position", ignored, err)
			}
			// The queue step holds the task with the link of its own result.
			g.ticks()
			g.onQueue(task)
		})
	}
}

func TestAgentResultKeepsTheLimitOfDependencies(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	g.runnerOf("r1", "a", 1, true)
	first, second := g.dependency("first"), g.dependency("second")
	task := g.started(g.project.Id)
	// 49 links are there already.
	for i := range 49 {
		g.link(task.Id, g.dependency("open "+strconv.Itoa(i)).Id)
	}
	g.tick()
	g.finishRun(g.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","blocked_by":[`+
		strconv.Itoa(first.Number)+`,`+strconv.Itoa(second.Number)+`]}`)
	if got := g.getTask(task.Id).BlockedBy; len(got) != 50 {
		t.Errorf("%d links, want 50", len(got))
	}
	var note string
	if err := g.pool.QueryRow(t.Context(), "SELECT body FROM comments WHERE code = $1", engine.CodeDependencyIgnored).Scan(&note); err != nil ||
		!strings.Contains(note, "#"+strconv.Itoa(second.Number)) || !strings.Contains(note, "50") {
		t.Errorf("note = %q, %v", note, err)
	}
}

func TestAgentResultOfAJudgmentLinksTheTask(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	g.runnerOf("r1", "a", 1, true)
	judge := agentStep("research")
	judge["agent"].(map[string]any)["result_schema"] = "judgment"
	steps := gatedSteps()
	steps[0] = judge
	w := decode[gen.Workflow](t, g.do(http.MethodPost, "/workflows", map[string]any{"name": "judged", "steps": steps}), http.StatusCreated)
	project := g.schedEnv.project("judged", w.Id)
	dep := g.dependency("library")
	task := g.started(project.Id)
	g.tick()
	g.finishRun(g.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Judged.","blocked_by":[`+strconv.Itoa(dep.Number)+`]}`)
	if got := g.getTask(task.Id).BlockedBy; len(got) != 1 {
		t.Errorf("blocked_by = %+v", got)
	}
}

// A started task keeps the queue step of its revision, so its dependency still
// holds it there after the workflow lost that step.
func TestAHeldTaskKeepsTheQueueStepOfItsRevision(t *testing.T) {
	t.Parallel()
	g := newGated(t)
	g.runnerOf("r1", "a", 1, true)
	held := g.waiting("held", g.dependency("the library"))
	g.exec(`UPDATE tasks SET workflow_revision_id = w.revision_id FROM projects p, workflows w
		WHERE tasks.id = $1 AND p.id = tasks.project_id AND w.id = p.workflow_id`, held.Id)

	w := decode[gen.Workflow](t, g.do(http.MethodGet, "/workflows/"+g.project.WorkflowId.String(), nil), http.StatusOK)
	decode[gen.Workflow](t, g.do(http.MethodPut, "/workflows/"+w.Id.String(), map[string]any{
		"name": w.Name, "version": w.Version, "steps": []map[string]any{agentStep("research"), agentStep("build")},
	}), http.StatusOK)

	g.ticks()
	g.onQueue(held)
}
