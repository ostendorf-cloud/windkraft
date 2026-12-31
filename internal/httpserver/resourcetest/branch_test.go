// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func (e *schedEnv) finishWith(run uuid.UUID, result string, pushed *bool) {
	e.t.Helper()
	zero := 0
	if err := e.run(engine.RunFinished{ExitCode: &zero, Result: &result, Pushed: pushed}, run); err != nil {
		e.t.Fatalf("RunFinished: %v", err)
	}
}

func (e *env) taskWithCode(id uuid.UUID, code string) bool {
	e.t.Helper()
	comments := decode[gen.CommentList](e.t, e.do(http.MethodGet, "/tasks/"+id.String()+"/comments", nil), http.StatusOK)
	for _, c := range comments.Items {
		if c.Code != nil && *c.Code == code {
			return true
		}
	}
	return false
}

func TestTheFirstPushEnabledRunNamesTheBranch(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	want := fmt.Sprintf("windkraft/%d", task.Number)
	if task.Branch != want || task.BranchPushed {
		t.Errorf("branch %q pushed %v, want %q not pushed", task.Branch, task.BranchPushed, want)
	}
	if start.Branch != "chore/task" || start.BranchPushed || e.getTask(task.Id).Branch != start.Branch || !strings.Contains(start.Brief, "Task branch: chore/task.") {
		t.Errorf("start frame: branch %q pushed %v", start.Branch, start.BranchPushed)
	}
}

func TestAPlanResultNamesTheBranch(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	no := false
	e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c","branch":"feat/some-change"}`, &no)

	got := e.getTask(task.Id)
	if got.Branch != "feat/some-change" || got.BranchPushed {
		t.Fatalf("branch %q pushed %v", got.Branch, got.BranchPushed)
	}
	if !e.taskWithCode(task.Id, engine.CodeBranchNamed) {
		t.Error("the new name is not noted on the task")
	}
}

func TestAClashOfAProposalGetsASuffixOfFourHexCharacters(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	first := e.newTask(project.Id, "first")
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+first.Id.String(), map[string]any{"branch": "feat/some-change"}), http.StatusOK)

	task, start := e.running(project.Id)
	no := false
	e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c","branch":"feat/some-change"}`, &no)
	got := e.getTask(task.Id)
	if !regexp.MustCompile(`^feat/some-change-[0-9a-f]{4}$`).MatchString(got.Branch) {
		t.Fatalf("branch %q", got.Branch)
	}
	if first := e.getTask(first.Id); first.Branch != "feat/some-change" {
		t.Errorf("the other task lost its name: %q", first.Branch)
	}
}

func TestALongProposalStaysWithinSixtyCharactersWhenItGetsASuffix(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	long := "feat/" + strings.Repeat("a", 55)
	first := e.newTask(project.Id, "first")
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+first.Id.String(), map[string]any{"branch": long}), http.StatusOK)
	task, start := e.running(project.Id)
	no := false
	e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c","branch":"`+long+`"}`, &no)
	got := e.getTask(task.Id)
	if len(long) != 60 || len(got.Branch) > 60 || got.Branch == long {
		t.Fatalf("branch %q (%d)", got.Branch, len(got.Branch))
	}
}

func TestAnInvalidProposalMakesTheResultInvalid(t *testing.T) {
	t.Parallel()
	for name, branch := range map[string]string{
		"the prefix of the server":   "windkraft/x",
		"a legacy name":              "windkraft/12",
		"an unknown type":            "feature/x",
		"upper case":                 "feat/Upper",
		"no type":                    "main",
		"the default branch":         "feat/the-default",
		"an option":                  "--force",
		"more than sixty characters": "feat/" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, _ := reportsEnv(t)
			e.exec("UPDATE projects SET default_branch = 'feat/the-default' WHERE id = $1", project.Id)
			task, start := e.running(project.Id)
			no := false
			e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c","branch":"`+branch+`"}`, &no)
			var state, failure string
			if err := e.pool.QueryRow(t.Context(), "SELECT state, coalesce(failure, '') FROM runs WHERE id = $1", start.RunID).Scan(&state, &failure); err != nil {
				t.Fatal(err)
			}
			if state != "failed" || failure != "invalid_result" {
				t.Errorf("run %s %s", state, failure)
			}
			if got := e.getTask(task.Id); got.Branch != start.Branch {
				t.Errorf("the branch changed to %q", got.Branch)
			}
		})
	}
}

func TestAProposalAfterThePushIsIgnoredWithANote(t *testing.T) {
	t.Parallel()
	for name, pushed := range map[string]*bool{"pushed": new(true), "absent": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, _ := reportsEnv(t)
			task, start := e.running(project.Id)
			e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c","branch":"feat/too-late"}`, pushed)
			got := e.getTask(task.Id)
			if got.Branch != start.Branch || !got.BranchPushed {
				t.Errorf("branch %q pushed %v", got.Branch, got.BranchPushed)
			}
			if !e.taskWithCode(task.Id, engine.CodeBranchKept) {
				t.Error("the ignored proposal is not noted")
			}
		})
	}
}

func TestAFinishedRunMarksTheBranchAsPushedOnlyWhenTheRunnerSaysSo(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	empty, start := e.running(project.Id)
	e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c"}`, new(false))
	if got := e.getTask(empty.Id); got.BranchPushed {
		t.Error("an empty branch counts as pushed")
	}
	work, start := e.running(project.Id)
	e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c"}`, new(true))
	if got := e.getTask(work.Id); !got.BranchPushed {
		t.Error("a pushed branch is not marked")
	}
}

func TestAPushedRunMarksTheBranchEvenWhenItsResultIsInvalid(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	e.finishWith(start.RunID, `{"outcome":"nonsense","comment":"c"}`, new(true))
	if got := e.getTask(task.Id); !got.BranchPushed {
		t.Fatal("a pushed branch is not marked")
	}
}

func TestCreateTaskWithABranch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	e.exec("UPDATE projects SET default_branch = 'feat/the-default' WHERE id = $1", project.Id)

	created := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project.Id, "title": "x", "branch": "fix/docs-favicon-base-path",
	}), http.StatusCreated)
	if created.Branch != "fix/docs-favicon-base-path" || created.BranchPushed {
		t.Errorf("branch %q pushed %v", created.Branch, created.BranchPushed)
	}

	post := func(branch string) int {
		return e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "y", "branch": branch}).Code
	}
	for _, branch := range []string{"windkraft/12", "main", "feature/x", "feat/Upper", "feat/a--b", "feat/-a", "feat/the-default", "feat/" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if status := post(branch); status != http.StatusBadRequest {
			t.Errorf("the branch %q: status %d", branch, status)
		}
	}
	p := expectProblem(t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "z", "branch": "Bad"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "branch", gen.InvalidFormat)

	// A clash is a conflict and no name with a suffix.
	expectProblem(t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project.Id, "title": "again", "branch": "fix/docs-favicon-base-path",
	}), http.StatusConflict, gen.Conflict)

	// The same name in another project is fine.
	w := e.workflow("other", "one")
	other := e.project("other", w.Id)
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": other.Id, "title": "x", "branch": "fix/docs-favicon-base-path",
	}), http.StatusCreated)
}

func TestUpdateTaskBranch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	a := e.newTask(project.Id, "a")
	b := e.newTask(project.Id, "b")
	path := func(task gen.Task) string { return "/tasks/" + task.Id.String() }

	got := decode[gen.Task](t, e.do(http.MethodPatch, path(a), map[string]any{"branch": "feat/a"}), http.StatusOK)
	if got.Branch != "feat/a" {
		t.Fatalf("branch %q", got.Branch)
	}
	// The name stays when the field is absent or the same.
	got = decode[gen.Task](t, e.do(http.MethodPatch, path(a), map[string]any{"title": "renamed"}), http.StatusOK)
	if got.Branch != "feat/a" {
		t.Fatalf("branch %q", got.Branch)
	}
	decode[gen.Task](t, e.do(http.MethodPatch, path(a), map[string]any{"branch": "feat/a"}), http.StatusOK)

	expectProblem(t, e.do(http.MethodPatch, path(b), map[string]any{"branch": "feat/a"}), http.StatusConflict, gen.Conflict)
	p := expectProblem(t, e.do(http.MethodPatch, path(b), map[string]any{"branch": "windkraft/5"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "branch", gen.InvalidFormat)
	expectProblem(t, e.do(http.MethodPatch, path(b), map[string]any{"branch": "nope"}), http.StatusBadRequest, gen.ValidationFailed)

	// After the push the name is final.
	e.exec("UPDATE tasks SET branch_pushed = true WHERE id = $1", a.Id)
	expectProblem(t, e.do(http.MethodPatch, path(a), map[string]any{"branch": "feat/other"}), http.StatusConflict, gen.Conflict)
	got = decode[gen.Task](t, e.do(http.MethodPatch, path(a), map[string]any{"branch": "feat/a", "title": "still fine"}), http.StatusOK)
	if got.Branch != "feat/a" || !got.BranchPushed || got.Title != "still fine" {
		t.Errorf("task %+v", got)
	}
}

func TestACleanupNamesTheBranchOfTheTask(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	e.finishWith(start.RunID, `{"outcome":"no_questions","comment":"c","branch":"chore/cleanup-me"}`, new(false))
	e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", nil)
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	if got := e.hub.cleanupBranches[task.Id]; got != "chore/cleanup-me" {
		t.Errorf("the cleanup names the branch %q", got)
	}
}

func TestTheBranchDoesNotChangeWhileARunUsesIt(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	path := "/tasks/" + task.Id.String()

	expectProblem(t, e.do(http.MethodPatch, path, map[string]any{"branch": "feat/new-name"}), http.StatusConflict, gen.Conflict)
	if got := e.getTask(task.Id); got.Branch != start.Branch {
		t.Fatalf("branch %q, want %q", got.Branch, start.Branch)
	}
	// Other fields still go through.
	got := decode[gen.Task](t, e.do(http.MethodPatch, path, map[string]any{"title": "renamed"}), http.StatusOK)
	if got.Title != "renamed" || got.Branch != start.Branch {
		t.Errorf("task %+v", got)
	}
}

// planRun walks a new task to the run of its Plan step. Research leaves the
// branch unpushed.
func planRun(t *testing.T) (*walker, engine.RunStart) {
	t.Helper()
	w := newWalker(t, false)
	w.settle()
	research := w.e.hub.lastStart(t)
	w.e.finishWith(research.RunID, okResult("no_questions"), new(false))
	w.settle()
	start := w.e.hub.lastStart(t)
	if start.StepKey != "plan" {
		t.Fatalf("the last run is of step %q, want plan", start.StepKey)
	}
	return w, start
}

func TestAPlanWithoutABranchNameIsRefused(t *testing.T) {
	t.Parallel()
	const (
		unnamed  = `{"outcome":"planned","comment":"c","description":"## Plan"}`
		misnamed = `{"outcome":"planned","comment":"c","description":"## Plan","branch_name":"feat/some-change"}`
		named    = `{"outcome":"planned","comment":"c","description":"## Plan","branch":"feat/some-change"}`
	)
	for name, c := range map[string]struct {
		result  string
		pushed  *bool
		byHand  string
		refused bool
		mention string
	}{
		"no branch":                {result: unnamed, pushed: new(false), refused: true, mention: "needs the field branch"},
		"branch under another key": {result: misnamed, pushed: new(false), refused: true, mention: `the field "branch_name"`},
		"the branch is pushed":     {result: unnamed, pushed: new(true)},
		"the runner says nothing":  {result: unnamed},
		"a person named it":        {result: unnamed, pushed: new(false), byHand: "feat/by-a-person"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, start := planRun(t)
			if c.byHand != "" {
				// The API keeps the name while a run uses it.
				w.e.exec("UPDATE tasks SET branch = $2 WHERE id = $1", w.task, c.byHand)
			}
			before := w.e.getTask(w.task)
			w.e.finishWith(start.RunID, c.result, c.pushed)

			if !c.refused {
				if got := w.at("plan_approval", "waiting_for_person"); got.Branch != before.Branch {
					t.Errorf("branch %q, want %q", got.Branch, before.Branch)
				}
				return
			}
			var state, failure string
			if err := w.e.pool.QueryRow(t.Context(), "SELECT state, coalesce(failure, '') FROM runs WHERE id = $1", start.RunID).Scan(&state, &failure); err != nil {
				t.Fatal(err)
			}
			if state != "failed" || failure != "invalid_result" {
				t.Errorf("run %s %s, want failed invalid_result", state, failure)
			}
			if got := w.e.getTask(w.task); got.Description != before.Description {
				t.Errorf("the refused plan replaced the description: %q", got.Description)
			}

			w.settle()
			again := w.e.hub.lastStart(t)
			if again.RunID == start.RunID || !again.Resume {
				t.Fatalf("no second run that resumes the session: resume %v", again.Resume)
			}
			for _, want := range []string{"Why your last run was not accepted", c.mention} {
				if !strings.Contains(again.Brief, want) {
					t.Errorf("the brief of the second run lacks %q", want)
				}
			}
			w.e.finishWith(again.RunID, named, new(false))
			if got := w.at("plan_approval", "waiting_for_person"); got.Branch != "feat/some-change" {
				t.Errorf("branch %q after the second result", got.Branch)
			}
		})
	}
}

func TestASecondPlanWithoutABranchNameNeedsAttention(t *testing.T) {
	t.Parallel()
	w, start := planRun(t)
	w.e.finishWith(start.RunID, okResult("planned"), new(false))
	w.settle()
	again := w.e.hub.lastStart(t)
	w.e.finishWith(again.RunID, okResult("planned"), new(false))

	got := w.e.getTask(w.task)
	if got.State != gen.TaskStateNeedsAttention || got.AttentionReason == nil || *got.AttentionReason != "run_failed" {
		t.Fatalf("the task is %s (%v), want needs_attention with run_failed", got.State, got.AttentionReason)
	}
}

func TestAStoppedRunThatPushedMarksTheBranch(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		action  string // Empty for a stop of a person.
		stopped bool
	}{
		"stop":                            {"", true},
		"defer":                           {"defer", true},
		"defer, the run ended by itself":  {"defer", false},
		"cancel":                          {"cancel", true},
		"cancel, the run ended by itself": {"cancel", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, runner := reportsEnv(t)
			task, start := e.running(project.Id)
			path := "/tasks/" + task.Id.String()
			if c.action == "" {
				if err := e.svc.StopRunByUser(t.Context(), start.RunID); err != nil {
					t.Fatalf("StopRunByUser: %v", err)
				}
			} else {
				decode[gen.Task](t, e.do(http.MethodPost, path+"/"+c.action, nil), http.StatusOK)
			}
			if err := e.run(engine.RunFinished{Stopped: c.stopped, Pushed: new(true)}, start.RunID); err != nil {
				t.Fatalf("RunFinished: %v", err)
			}
			if got := e.getTask(task.Id); !got.BranchPushed {
				t.Fatal("the pushed branch is not marked")
			}
			if c.action == "cancel" {
				return
			}
			expectProblem(t, e.do(http.MethodPatch, path, map[string]any{"branch": "feat/other"}), http.StatusConflict, gen.Conflict)

			// The task goes on with another runner, which takes the branch.
			if c.action == "defer" {
				decode[gen.Task](t, e.do(http.MethodPost, path+"/activate", nil), http.StatusOK)
				e.switchRunner(runner, false) // An active task moves only off a paused runner.
			}
			other := e.runnerOf("r2", "other", 1, true)
			decode[gen.Task](t, e.rebind(task.Id, other), http.StatusOK)
			e.tick()
			next := e.hub.startOf(t, task.Id)
			if next.RunID == start.RunID || !next.BranchPushed || next.Branch != start.Branch {
				t.Errorf("start on the other runner: new run %v, branch %q pushed %v", next.RunID != start.RunID, next.Branch, next.BranchPushed)
			}
			if got := e.getTask(task.Id); got.RunnerId == nil || *got.RunnerId != other {
				t.Errorf("runner = %v, want %v", got.RunnerId, other)
			}
		})
	}
}

func TestTheBranchKeepsItsNameUntilADeferredRunHasEnded(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	path := "/tasks/" + task.Id.String()
	decode[gen.Task](t, e.do(http.MethodPost, path+"/defer", nil), http.StatusOK)
	expectProblem(t, e.do(http.MethodPatch, path, map[string]any{"branch": "feat/other"}), http.StatusConflict, gen.Conflict)
	if err := e.run(engine.RunFinished{Stopped: true}, start.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	decode[gen.Task](t, e.do(http.MethodPatch, path, map[string]any{"branch": "feat/other"}), http.StatusOK)
}

func TestIdleBranchUpgrade(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	e.exec("UPDATE projects SET default_branch='chore/task' WHERE id=$1", project.Id)
	active, run := e.running(project.Id)
	e.exec("UPDATE tasks SET branch=$2 WHERE id=$1", active.Id, active.Branch)
	legacy := e.newTask(project.Id, "pending without a commit")
	e.exec("UPDATE tasks SET push_confirmed_run=$2 WHERE id=$1", legacy.Id, run.RunID)
	first := e.started(project.Id)
	for i := range 100 {
		e.newTask(project.Id, fmt.Sprintf("page task %d", i))
	}
	second := e.newTask(project.Id, "fix(app)!: Save draft")
	e.apply(second.Id, engine.Command{Kind: engine.CmdStart})
	e.exec("UPDATE tasks SET step_status='waiting_for_person' WHERE id=$1", second.Id)
	pushed := e.newTask(project.Id, "already pushed")
	e.exec("UPDATE tasks SET branch_pushed=true WHERE id=$1", pushed.Id)
	var assigned string
	for range 2 {
		if err := e.svc.NameIdleBranches(t.Context()); err != nil {
			t.Fatal(err)
		}
		if e.getTask(active.Id).Branch != active.Branch || e.getTask(legacy.Id).Branch != legacy.Branch {
			t.Fatal("renamed an active or unresolved branch")
		}
		name := e.getTask(first.Id).Branch
		if assigned != "" && assigned != name {
			t.Fatalf("renamed %s to %s", assigned, name)
		}
		if !regexp.MustCompile(`^chore/task-[0-9a-f]{4}$`).MatchString(name) {
			t.Fatal(name)
		}
		assigned = name
		if got := e.getTask(second.Id); got.Branch != "fix/save-draft" {
			t.Fatal(got.Branch)
		}
		if got := e.getTask(pushed.Id); got.Branch != pushed.Branch {
			t.Fatal(got.Branch)
		}
	}
}

func TestPushedTemporaryBranchStopsBeforeDispatch(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task := e.started(project.Id)
	e.exec("UPDATE tasks SET branch_pushed=true WHERE id=$1", task.Id)
	e.tick()
	got := e.getTask(task.Id)
	if got.State != "needs_attention" || got.Branch != task.Branch || len(e.hub.started()) != 0 {
		t.Fatalf("state %s, branch %s, starts %v", got.State, got.Branch, e.hub.started())
	}
}

func TestOldRunCannotConfirmTemporaryBranch(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.exec("UPDATE tasks SET branch=$2 WHERE id=$1", task.Id, task.Branch)
	start.Branch = task.Branch
	ok, reason, err := e.svc.Reports().Confirm(t.Context(), runner, task.Id, start.Lease, engine.EffectPush, pushIntent(start))
	if err != nil || ok || !strings.Contains(reason, "temporary") || e.confirmedPush(task.Id) != nil {
		t.Fatalf("confirmation %v %q %v", ok, reason, err)
	}
}

func TestReadOnlyOpenPRProtectsTheFirstRequest(t *testing.T) {
	t.Parallel()
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%t", existing), func(t *testing.T) {
			e := newSchedEnv(t)
			wf := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "read", "steps": []any{map[string]any{
				"key": "open_pr", "name": "Open PR", "type": "agent", "agent": map[string]any{"instruction": "Check the pull request.", "push": false},
				"outcomes": []any{map[string]any{"key": "opened", "to": "done"}},
			}}}), http.StatusCreated)
			project := e.project("shop", wf.Id)
			e.runnerOf("r1", "personal", 1, true)
			task := e.started(project.Id)
			e.exec("UPDATE tasks SET branch_pushed=true WHERE id=$1", task.Id)
			if existing {
				e.exec("UPDATE tasks SET pull_request_url='https://github.com/example/shop/pull/3' WHERE id=$1", task.Id)
			}
			e.tick()
			got := e.getTask(task.Id)
			if existing {
				if start := e.hub.startOf(t, task.Id); start.Push || start.Branch != task.Branch {
					t.Fatalf("existing PR branch %s push %v", start.Branch, start.Push)
				}
			} else if got.State != "needs_attention" || got.AttentionDetail == nil || !strings.Contains(*got.AttentionDetail, task.Branch) || len(e.hub.started()) != 0 {
				t.Fatalf("state %s starts %v", got.State, e.hub.started())
			}
		})
	}
}

func TestTemporaryPendingPushSurvivesUpgradeAndRetry(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.confirmPush(runner, start)
	e.exec("UPDATE tasks SET branch=$2 WHERE id=$1", task.Id, task.Branch)
	if err := e.svc.LoseRun(t.Context(), start.RunID, "gone", engine.LossNotReported); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.NameIdleBranches(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.tick()
	got := e.getTask(task.Id)
	if id := e.confirmedPush(task.Id); id == nil || *id != start.RunID || got.Branch != task.Branch || got.State != "needs_attention" || len(e.hub.started()) != 1 {
		t.Fatalf("confirmation %v branch %s state %s starts %v", id, got.Branch, got.State, e.hub.started())
	}
}

func TestConcurrentAgentBranchClaims(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	a, first := e.running(project.Id)
	b, second := e.running(project.Id)
	results := make(chan error, 2)
	for _, start := range []engine.RunStart{first, second} {
		go func() {
			result := `{"outcome":"no_questions","comment":"Ready.","branch":"fix/same"}`
			results <- e.svc.Reports().RunFinished(t.Context(), start.RunID, engine.RunFinished{Lease: start.Lease, ExitCode: new(0), Result: &result, Pushed: new(false)})
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	left, right := e.getTask(a.Id).Branch, e.getTask(b.Id).Branch
	if right == "fix/same" {
		left, right = right, left
	}
	if left != "fix/same" || !regexp.MustCompile(`^fix/same-[0-9a-f]{4}$`).MatchString(right) {
		t.Fatalf("branches %s and %s", left, right)
	}
}

func TestDispatchRetriesAConcurrentBranchClaim(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	loser := e.started(project.Id)
	winner := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project.Id, "title": "competing edit", "state": "backlog",
	}), http.StatusCreated)
	// The edit is invisible to the candidate lookup. The unique index
	// makes the automatic assignment wait until the edit commits.
	tx := e.holdTask(winner.Id)
	if _, err := tx.Exec(t.Context(), "UPDATE tasks SET branch='chore/task' WHERE id=$1", winner.Id); err != nil {
		t.Fatal(err)
	}
	ticked := make(chan error, 1)
	go func() { ticked <- e.svc.Tick(t.Context()) }()
	e.waitForLocks(tx, 1)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-ticked; err != nil {
		t.Fatal(err)
	}
	if len(e.hub.started()) != 1 {
		t.Fatalf("starts during retry %v", e.hub.started())
	}
	e.startedFrames()
	e.apply(winner.Id, engine.Command{Kind: engine.CmdActivate})
	e.tick()
	if len(e.hub.started()) != 2 {
		t.Fatalf("starts after edit %v", e.hub.started())
	}
	for _, id := range []uuid.UUID{winner.Id, loser.Id} {
		start := e.hub.startOf(t, id)
		name := e.getTask(id).Branch
		if start.Branch != name || !strings.Contains(start.Brief, "Task branch: "+name+".") {
			t.Fatalf("task %s persisted %q but dispatched %q or a stale brief", id, name, start.Branch)
		}
	}
	if name := e.getTask(loser.Id).Branch; !regexp.MustCompile(`^chore/task-[0-9a-f]{4}$`).MatchString(name) {
		t.Fatalf("losing task kept %q", name)
	}
}
