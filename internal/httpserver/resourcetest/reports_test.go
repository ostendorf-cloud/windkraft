// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

func ptr[T any](v T) *T { return &v }

// running creates a task of a person on the first step of the flow of
// taskFlow, starts its run on a connected runner and returns both.
func (e *schedEnv) running(project uuid.UUID) (gen.Task, engine.RunStart) {
	e.t.Helper()
	task := e.started(project)
	e.tick()
	return task, e.hub.startOf(e.t, task.Id)
}

// reportsEnv is a server with a runner and the flow of taskFlow.
func reportsEnv(t *testing.T) (*schedEnv, gen.Project, uuid.UUID) {
	t.Helper()
	e := newSchedEnv(t)
	_, project := e.taskFlow()
	runner := e.runnerOf("r1", "personal", 4, true)
	return e, project, runner
}

func (e *schedEnv) run(finished engine.RunFinished, run uuid.UUID) error {
	if finished.Lease == 0 {
		finished.Lease = e.leaseOfRun(run)
	}
	return e.svc.Reports().RunFinished(e.t.Context(), run, finished)
}

func TestRunFinishedWithAValidResult(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)

	result := `{"outcome":"questions","comment":"Two questions.","description":"## New text","pull_request_url":"https://github.com/example/shop/pull/3",
		"questions":[{"id":"q1","title":"Paging","body":"Which?","recommended":"cursor"}]}`
	e.finishRun(start.RunID, result)

	got := e.getTask(task.Id)
	if stepOf(got) != "answers" || got.State != gen.TaskState("active") || got.PendingRequest == nil || got.PendingRequest.Questions == nil ||
		len(*got.PendingRequest.Questions) != 1 || got.Description != "## New text" || got.PullRequestUrl == nil || got.CurrentRunId != nil {
		t.Fatalf("task = %+v", got)
	}
	var state, outcome string
	if err := e.pool.QueryRow(t.Context(), "SELECT state, outcome FROM runs WHERE id = $1", start.RunID).Scan(&state, &outcome); err != nil || state != "succeeded" || outcome != "questions" {
		t.Errorf("run = %s %s, %v", state, outcome, err)
	}
	comments := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
	if len(comments.Items) != 1 || comments.Items[0].Kind != gen.CommentKind("result") || comments.Items[0].RunId == nil || *comments.Items[0].RunId != start.RunID {
		t.Errorf("comments = %+v", comments.Items)
	}

	// The same frame again changes nothing and is no error.
	if err := e.run(engine.RunFinished{Result: ptr(result)}, start.RunID); err != nil {
		t.Errorf("a repeated frame: %v", err)
	}
	if again := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK); len(again.Items) != 1 {
		t.Errorf("a repeated frame wrote %d comments", len(again.Items))
	}
}

func TestRunFinishedBlocked(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)

	// Everything but the comment of a blocked result is ignored.
	e.finishRun(start.RunID, `{"outcome":"blocked","comment":"I have no access.","description":"ignored","pull_request_url":"https://github.com/example/shop/pull/3",
		"new_tasks":[{"title":"ignored"}]}`)
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("agent_blocked") ||
		got.AttentionDetail == nil || *got.AttentionDetail != "I have no access." || got.Description == "ignored" || got.PullRequestUrl != nil {
		t.Errorf("task = %+v", got)
	}
	var tasks int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM tasks").Scan(&tasks); err != nil || tasks != 1 {
		t.Errorf("tasks = %d, %v", tasks, err)
	}
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", start.RunID).Scan(&state); err != nil || state != "succeeded" {
		t.Errorf("a blocked run counts as succeeded: %q, %v", state, err)
	}
}

func TestRunFinishedFailuresRepeatOnceThenNeedAttention(t *testing.T) {
	t.Parallel()

	zero, one := 0, 1
	tests := []struct {
		name    string
		fin     engine.RunFinished
		failure string
	}{
		{"exit code", engine.RunFinished{ExitCode: &one}, "exit_code"},
		{"no result", engine.RunFinished{ExitCode: &zero}, "no_result"},
		{"blank result", engine.RunFinished{ExitCode: &zero, Result: ptr("  \n")}, "no_result"},
		{"timeout", engine.RunFinished{TimedOut: true}, "timeout"},
		{"runner error", engine.RunFinished{Error: ptr("could not start the agent")}, "runner_error"},
		{"not valid JSON", engine.RunFinished{ExitCode: &zero, Result: ptr("not json")}, "invalid_result"},
		{"a result of the wrong shape", engine.RunFinished{ExitCode: &zero, Result: ptr(`{"comment":"no outcome"}`)}, "invalid_result"},
		{"an outcome the step lacks", engine.RunFinished{ExitCode: &zero, Result: ptr(okResult("nonsense"))}, "invalid_result"},
		{"a placeholder comment", engine.RunFinished{ExitCode: &zero, Result: ptr(`{"outcome":"no_questions","comment":"PLACEHOLDER"}`)}, "invalid_result"},
		{"a too long comment", engine.RunFinished{ExitCode: &zero, Result: ptr(`{"outcome":"no_questions","comment":"` + strings.Repeat("x", 20001) + `"}`)}, "invalid_result"},
		{"a pull request of another repository", engine.RunFinished{ExitCode: &zero, Result: ptr(`{"outcome":"no_questions","comment":"x","pull_request_url":"https://github.com/other/repo/pull/1"}`)}, "invalid_result"},
		{"a pull request that is no pull request", engine.RunFinished{ExitCode: &zero, Result: ptr(`{"outcome":"no_questions","comment":"x","pull_request_url":"https://github.com/example/shop/issues/1"}`)}, "invalid_result"},
		{"the runner could not read the result as text", engine.RunFinished{ExitCode: &zero, Error: ptr("the result file is not valid UTF-8")}, "runner_error"},
		{"two questions with the same id", engine.RunFinished{ExitCode: &zero, Result: ptr(`{"outcome":"questions","comment":"x","questions":[{"id":"q","title":"a","body":"b"},{"id":"q","title":"c","body":"d"}]}`)}, "invalid_result"},
		{"a NUL character in a text", engine.RunFinished{ExitCode: &zero, Result: ptr(`{"outcome":"no_questions","comment":"a\u0000b"}`)}, "invalid_result"},
		{"a result over the size limit", engine.RunFinished{ExitCode: &zero, Result: ptr(strings.Repeat("a", engine.MaxResultBytes+1))}, "invalid_result"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, project, _ := reportsEnv(t)
			task, start := e.running(project.Id)

			if err := e.run(tt.fin, start.RunID); err != nil {
				t.Fatalf("RunFinished: %v", err)
			}
			var failure *string
			if err := e.pool.QueryRow(t.Context(), "SELECT failure FROM runs WHERE id = $1", start.RunID).Scan(&failure); err != nil || failure == nil || *failure != tt.failure {
				t.Errorf("failure = %v, want %s (%v)", failure, tt.failure, err)
			}
			// The first failure repeats the run.
			if st, status := e.state(task.Id); st != "active" || status != "waiting" {
				t.Fatalf("after the first failure: %s/%s", st, status)
			}
			e.tick()
			second := e.hub.lastStart(t)
			if second.RunID == start.RunID || !second.Resume {
				t.Fatalf("the repeat = %+v", second)
			}
			if err := e.run(tt.fin, second.RunID); err != nil {
				t.Fatalf("RunFinished: %v", err)
			}
			got := e.getTask(task.Id)
			if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("run_failed") {
				t.Errorf("after the second failure: %+v", got)
			}
		})
	}
}

func TestRunFinishedUsageLimitPausesTheAccount(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)

	until := e.clock.Now().Add(3 * time.Hour)
	if err := e.run(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &until}, start.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	if st, status := e.state(task.Id); st != "active" || status != "waiting" {
		t.Fatalf("task = %s/%s", st, status)
	}
	var account string
	var paused time.Time
	if err := e.pool.QueryRow(t.Context(), "SELECT account, paused_until FROM limit_pauses WHERE agent_type = 'claude'").Scan(&account, &paused); err != nil || account != "personal" || paused.Sub(until).Abs() > time.Millisecond { // The database keeps microseconds.
		t.Errorf("pause = %s until %v, %v (runner %v)", account, paused, err, runner)
	}
	// The pause holds the next run back and does not count as a failure.
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("a run started during the pause: %d starts", len(e.hub.starts))
	}
	e.clock.Advance(4 * time.Hour)
	e.tick()
	if len(e.hub.starts) != 2 {
		t.Fatalf("starts = %d", len(e.hub.starts))
	}
	// Another usage limit without a reset time pauses for an hour.
	if err := e.run(engine.RunFinished{UsageLimit: true}, e.hub.lastStart(t).RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	if err := e.pool.QueryRow(t.Context(), "SELECT paused_until FROM limit_pauses WHERE account = 'personal'").Scan(&paused); err != nil || paused.Sub(e.clock.Now().Add(time.Hour)).Abs() > time.Millisecond {
		t.Errorf("default pause until %v, %v", paused, err)
	}
	if st := e.getTask(task.Id).State; st != gen.TaskState("active") {
		t.Errorf("usage limits moved the task to %s", st)
	}
}

func TestRunFinishedStopped(t *testing.T) {
	t.Parallel()

	t.Run("a stop of a person needs attention", func(t *testing.T) {
		e, project, _ := reportsEnv(t)
		task, start := e.running(project.Id)
		if err := e.svc.StopRunByUser(t.Context(), start.RunID); err != nil {
			t.Fatalf("StopRunByUser: %v", err)
		}
		if len(e.hub.stops) != 1 || e.hub.stops[0] != start.RunID {
			t.Errorf("stops = %v", e.hub.stops)
		}
		if err := e.run(engine.RunFinished{Stopped: true}, start.RunID); err != nil {
			t.Fatalf("RunFinished: %v", err)
		}
		got := e.getTask(task.Id)
		if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("stopped") {
			t.Errorf("task = %+v", got)
		}
		var state string
		_ = e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", start.RunID).Scan(&state)
		if state != "stopped" {
			t.Errorf("run state = %s", state)
		}
		if err := e.svc.StopRunByUser(t.Context(), start.RunID); err == nil {
			t.Error("a run that ended was stopped again")
		}
	})
	t.Run("a stop caused by a defer or a cancel does not move the task", func(t *testing.T) {
		e, project, _ := reportsEnv(t)
		task, start := e.running(project.Id)
		decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/defer", nil), http.StatusOK)
		if len(e.hub.stops) != 1 {
			t.Fatalf("the defer sent %d stop frames", len(e.hub.stops))
		}
		if err := e.run(engine.RunFinished{Stopped: true}, start.RunID); err != nil {
			t.Fatalf("RunFinished: %v", err)
		}
		if st := e.getTask(task.Id).State; st != gen.TaskState("backlog") {
			t.Errorf("task = %s", st)
		}
	})
}

func TestALateResultDoesNotMoveTheTask(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)

	// The task was deferred and started again: the old run is stale.
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/defer", nil), http.StatusOK)
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/activate", nil), http.StatusOK)
	e.tick()
	fresh := e.hub.lastStart(t)
	if fresh.RunID == start.RunID {
		t.Fatal("no new run")
	}

	if err := e.run(engine.RunFinished{Result: ptr(okResult("no_questions"))}, start.RunID); err != nil {
		t.Fatalf("a late result must be acknowledged: %v", err)
	}
	if st, status := e.state(task.Id); st != "active" || status != "running" || stepOf(e.getTask(task.Id)) != "research" {
		t.Errorf("the late result moved the task: %s/%s", st, status)
	}
	// An unknown run is acknowledged too.
	if err := e.run(engine.RunFinished{Result: ptr(okResult("no_questions"))}, uuid.New()); err != nil {
		t.Errorf("an unknown run: %v", err)
	}
}

func TestResultCreatesTasksAndSuggestions(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	other := e.project("tool-project", e.workflow("plain", "only").Id)
	archived := e.project("archived-project", e.workflow("plain2", "only").Id)
	decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settingsBody(other.Id, archived.Id, nil)), http.StatusOK)
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+archived.Id.String(), map[string]any{"archived": true}), http.StatusConflict)
	// The settings name the archived project, so archive it by hand to see the fallback.
	e.exec("UPDATE projects SET archived = true WHERE id = $1", archived.Id)

	task, start := e.running(project.Id)
	e.finishRun(start.RunID, `{"outcome":"no_questions","comment":"Found some.",
		"new_tasks":[{"title":"Separate work","description":"Details.","priority":"high"}],
		"suggestions":[
			{"target":"tool","title":"Better retries","description":"Seen in the log of step research."},
			{"target":"prompt","title":"Clearer prompt","description":"The prompt says nothing about X."},
			{"target":"skill","title":"A skill idea","description":"Nothing configured."}]}`)

	list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks", nil), http.StatusOK)
	byTitle := map[string]gen.TaskSummary{}
	for _, it := range list.Items {
		byTitle[it.Title] = it
	}
	if len(list.Items) != 3 {
		t.Fatalf("tasks = %d: %v", len(list.Items), byTitle)
	}
	separate := byTitle["Separate work"]
	// The flow has no triage approval, so a task of an agent starts in the backlog.
	if separate.CreatedBy != gen.TaskCreator("agent") || separate.State != gen.TaskState("backlog") || separate.Priority != gen.PriorityHigh || separate.ProjectId != project.Id {
		t.Errorf("new task = %+v", separate)
	}
	full := e.getTask(separate.Id)
	if full.ParentTaskId == nil || *full.ParentTaskId != task.Id || full.Description != "Details." {
		t.Errorf("new task = %+v", full)
	}
	sugg := byTitle["Better retries"]
	if sugg.ProjectId != other.Id || sugg.SuggestionTarget == nil || *sugg.SuggestionTarget != gen.SuggestionTarget("tool") || sugg.Priority != gen.PriorityNormal {
		t.Errorf("suggestion task = %+v", sugg)
	}
	if _, ok := byTitle["Clearer prompt"]; ok {
		t.Error("a suggestion went to an archived project")
	}
	if _, ok := byTitle["A skill idea"]; ok {
		t.Error("a suggestion without a project became a task")
	}

	comments := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
	codes := map[string]int{}
	for _, c := range comments.Items {
		if c.Kind == gen.CommentKind("system") && c.Code != nil {
			codes[*c.Code]++
		}
	}
	if codes[engine.CodeTaskCreated] != 1 || codes[engine.CodeSuggestionTask] != 1 || codes[engine.CodeSuggestionNote] != 2 {
		t.Errorf("system comments = %v", codes)
	}
}

func TestResultCreatesTasksInAnotherProject(t *testing.T) {
	t.Parallel()
	e, a, _ := reportsEnv(t)
	b := e.project("other-repo", e.workflow("plain", "only").Id)
	gone := e.project("gone-repo", e.workflow("plain2", "only").Id)
	e.exec("UPDATE projects SET archived = true WHERE id = $1", gone.Id)
	// A second project of the own repository, first by name: the own one wins.
	twin := e.project("aaa-twin", e.workflow("plain3", "only").Id)
	e.exec("UPDATE projects SET repository_url = $1 WHERE id = $2", a.RepositoryUrl, twin.Id)

	task, start := e.running(a.Id)
	e.finishRun(start.RunID, `{"outcome":"no_questions","comment":"Split.","new_tasks":[
		{"title":"In B","description":"Plan B.","project":"`+b.RepositoryUrl+`"},
		{"title":"Here","project":"`+a.RepositoryUrl+`","blocked_by_new":[0,3]},
		{"title":"In B upper","project":" `+strings.ToUpper(b.RepositoryUrl)+` "},
		{"title":"Nowhere","description":"Lost?","project":"https://github.com/example/unknown"},
		{"title":"Archived","description":"Old.","project":"`+gone.RepositoryUrl+`"}]}`)

	list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks", nil), http.StatusOK)
	byTitle := map[string]gen.TaskSummary{}
	for _, it := range list.Items {
		byTitle[it.Title] = it
	}
	if len(list.Items) != 4 {
		t.Fatalf("tasks = %d: %v", len(list.Items), byTitle)
	}
	for title, want := range map[string]uuid.UUID{"In B": b.Id, "In B upper": b.Id, "Here": a.Id} {
		got := byTitle[title]
		if got.ProjectId != want || got.CreatedBy != gen.TaskCreator("agent") {
			t.Errorf("%s = %+v", title, got)
		}
		full := e.getTask(got.Id)
		if full.ParentTaskId == nil || *full.ParentTaskId != task.Id {
			t.Errorf("%s has parent %v", title, full.ParentTaskId)
		}
	}
	comments := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
	var inB, here, lost int
	for _, c := range comments.Items {
		if c.Code == nil {
			continue
		}
		switch {
		case *c.Code == engine.CodeTaskCreated && strings.Contains(c.Body, " in other-repo: In B"):
			inB++
		case *c.Code == engine.CodeTaskCreated && strings.HasSuffix(c.Body, ": Here") && !strings.Contains(c.Body, " in "):
			here++
		case *c.Code == engine.CodeTaskNotCreated && strings.Contains(c.Body, "Lost?") && strings.Contains(c.Body, "Nowhere"):
			lost++
		case *c.Code == engine.CodeTaskNotCreated && strings.Contains(c.Body, "Old.") && strings.Contains(c.Body, "Archived"):
			lost++
		}
	}
	if inB != 2 || here != 1 || lost != 2 {
		t.Errorf("notes: in B %d, here %d, not created %d", inB, here, lost)
	}
	// The positions of blocked_by_new still count the tasks that were not created.
	full := e.getTask(byTitle["Here"].Id)
	if len(full.BlockedBy) != 1 || full.BlockedBy[0].Id != byTitle["In B"].Id {
		t.Errorf("blocked_by = %+v", full.BlockedBy)
	}
	comments = decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+full.Id.String()+"/comments", nil), http.StatusOK)
	if !slices.ContainsFunc(comments.Items, func(c gen.Comment) bool {
		return c.Code != nil && *c.Code == engine.CodeDependencyIgnored && strings.Contains(c.Body, "new_tasks[3]")
	}) {
		t.Errorf("no note on the ignored dependency: %+v", comments.Items)
	}
}

func TestTriageStepsCreateNoWork(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	triage := agentStep("triage")
	triage["skip_for_user_tasks"] = true
	triage["agent"].(map[string]any)["result_schema"] = "judgment"
	steps := []map[string]any{triage, {
		"key": "approve", "name": "Approve", "type": "human", "skip_for_user_tasks": true,
		"human":    map[string]any{"kind": "approval"},
		"outcomes": []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "canceled"}},
	}, agentStep("build")}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "t", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 2, true)

	// A task of an agent enters the triage step. Its result creates nothing.
	parent := e.newTask(project.Id, "from an agent")
	e.exec("UPDATE tasks SET created_by = 'agent', created_by_user_id = NULL WHERE id = $1", parent.Id)
	e.tick()
	start := e.hub.lastStart(t)
	if start.StepKey != "triage" {
		t.Fatalf("step = %s", start.StepKey)
	}
	e.finishRun(start.RunID, `{"outcome":"ok","comment":"Judged.","new_tasks":[{"title":"nope"},{"title":"nope too","project":"https://github.com/example/shop"}],"suggestions":[{"target":"tool","title":"nope","description":"nope"}]}`)
	list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks", nil), http.StatusOK)
	if len(list.Items) != 1 {
		t.Errorf("a triage step created work: %d tasks", len(list.Items))
	}
	comments := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+parent.Id.String()+"/comments", nil), http.StatusOK)
	var noted bool
	for _, c := range comments.Items {
		noted = noted || (c.Code != nil && *c.Code == engine.CodeWorkIgnored)
	}
	if !noted {
		t.Error("the ignored work is not noted in a comment")
	}
	if got := e.getTask(parent.Id); stepOf(got) != "approve" || got.PendingRequest == nil {
		t.Errorf("task = %+v", got)
	}
}

func TestCheckFinished(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (*schedEnv, gen.Task, uuid.UUID) {
		e := newSchedEnv(t)
		steps := []map[string]any{
			agentStep("build"),
			{
				"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci"},
				"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
			},
			{
				"key": "merge", "name": "Merge", "type": "check", "check": map[string]any{"action": "merge_pull_request"},
				"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
			},
		}
		w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
		project := e.project("shop", w.Id)
		e.runnerOf("r1", "a", 1, true)
		task := e.started(project.Id)
		e.tick()
		e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
		e.tick()
		if len(e.hub.checks) != 1 {
			t.Fatalf("checks = %d", len(e.hub.checks))
		}
		return e, task, e.hub.checks[0].CheckID
	}

	t.Run("ok moves on and a repeat changes nothing", func(t *testing.T) {
		e, task, check := setup(t)
		if err := e.checkFinished(check, "ok", "All green."); err != nil {
			t.Fatalf("CheckFinished: %v", err)
		}
		if stepOf(e.getTask(task.Id)) != "merge" {
			t.Errorf("task = %+v", e.getTask(task.Id))
		}
		if err := e.checkFinished(check, "ok", "All green."); err != nil {
			t.Errorf("a repeated frame: %v", err)
		}
		if stepOf(e.getTask(task.Id)) != "merge" {
			t.Error("a repeated frame moved the task")
		}
		if len(e.hub.cancels) != 0 {
			t.Error("the check that ended was canceled")
		}
	})
	t.Run("failed goes where the outcome says, with the detail as a comment", func(t *testing.T) {
		e, task, check := setup(t)
		if err := e.checkFinished(check, "failed", "lint is red"); err != nil {
			t.Fatalf("CheckFinished: %v", err)
		}
		if stepOf(e.getTask(task.Id)) != "build" {
			t.Errorf("task = %+v", e.getTask(task.Id))
		}
		comments := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
		last := comments.Items[len(comments.Items)-1]
		if last.Kind != gen.CommentKind("result") || last.Body != "lint is red" || *last.Outcome != "failed" {
			t.Errorf("comment = %+v", last)
		}
	})
	t.Run("repeated checks show on the task until the check ends", func(t *testing.T) {
		e, task, check := setup(t)
		comments := func() int {
			return len(decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK).Items)
		}
		repeating := func() []string {
			if names := e.getTask(task.Id).RepeatingChecks; names != nil {
				return *names
			}
			return nil
		}
		before, starts := comments(), len(e.hub.starts)
		report := func(names ...string) {
			t.Helper()
			if err := e.svc.Reports().CheckRepeating(t.Context(), check, names); err != nil {
				t.Fatalf("CheckRepeating: %v", err)
			}
		}
		report("build", "e2e")
		report("build", "e2e")
		if got := repeating(); !slices.Equal(got, []string{"build", "e2e"}) {
			t.Errorf("repeating_checks = %q", got)
		}
		report()
		if got := e.getTask(task.Id).RepeatingChecks; got != nil {
			t.Errorf("repeating_checks = %q after an empty list", *got)
		}
		report("build")
		e.tick()
		if stepOf(e.getTask(task.Id)) != "ci" || comments() != before || len(e.hub.starts) != starts || len(e.hub.checks) != 1 {
			t.Errorf("a repeat moved the task, wrote a comment or started something")
		}
		if err := e.svc.Reports().CheckFinished(t.Context(), check, e.hub.checks[0].Lease, "failed", "build is red", false, nil); err != nil {
			t.Fatalf("CheckFinished: %v", err)
		}
		report("late")
		if got := repeating(); got != nil {
			t.Errorf("repeating_checks = %q after the check ended", got)
		}
		if err := e.svc.Reports().CheckRepeating(t.Context(), uuid.New(), []string{"x"}); err != nil {
			t.Errorf("unknown check: %v", err)
		}
	})
	t.Run("timeout and error need attention", func(t *testing.T) {
		for outcome, reason := range map[string]string{"timeout": "check_timeout", "error": "check_error"} {
			e, task, check := setup(t)
			if err := e.checkFinished(check, outcome, "detail"); err != nil {
				t.Fatalf("CheckFinished: %v", err)
			}
			got := e.getTask(task.Id)
			if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason(reason) {
				t.Errorf("%s: task = %+v", outcome, got)
			}
		}
	})
	t.Run("an unknown or canceled check is acknowledged", func(t *testing.T) {
		e, task, check := setup(t)
		if err := e.checkFinished(uuid.New(), "ok", ""); err != nil {
			t.Errorf("unknown check: %v", err)
		}
		decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", nil), http.StatusOK)
		if len(e.hub.cancels) != 1 || e.hub.cancels[0] != check {
			t.Errorf("cancels = %v", e.hub.cancels)
		}
		if err := e.checkFinished(check, "ok", ""); err != nil {
			t.Errorf("late result of a canceled check: %v", err)
		}
		if st := e.getTask(task.Id).State; st != gen.TaskState("canceled") {
			t.Errorf("task = %s", st)
		}
	})
}

func TestRunnerConnectedReconciles(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)

	lostTask, lost := e.running(project.Id)
	keptTask, kept := e.running(project.Id)
	_ = keptTask
	unwanted := uuid.New()
	over := e.newTask(project.Id, "over")
	e.do(http.MethodPost, "/tasks/"+over.Id.String()+"/cancel", nil)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, over.Id)
	other := e.runnerOf("r2", "b", 1, false)
	elsewhere := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", other, elsewhere.Id)

	rec, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{
		LiveRuns: []uuid.UUID{kept.RunID, unwanted}, Workspaces: []uuid.UUID{over.Id, elsewhere.Id, keptTask.Id},
	})
	if err != nil {
		t.Fatalf("RunnerConnected: %v", err)
	}
	// The run the runner does not list is lost: an interruption, so the task waits again.
	if st, status := e.state(lostTask.Id); st != "active" || status != "waiting" {
		t.Errorf("task of the lost run = %s/%s", st, status)
	}
	var state string
	_ = e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", lost.RunID).Scan(&state)
	if state != "lost" {
		t.Errorf("lost run state = %s", state)
	}
	if failures, interruptions := e.counted(lostTask.Id); failures != 0 || interruptions != 1 {
		t.Errorf("failures = %d, interruptions = %d, want 0 and 1", failures, interruptions)
	}
	if len(rec.LostRuns) != 1 || rec.LostRuns[0] != lost.RunID {
		t.Errorf("lost runs = %v, want %s", rec.LostRuns, lost.RunID)
	}
	if len(rec.StopRuns) != 1 || rec.StopRuns[0] != unwanted {
		t.Errorf("stop runs = %v", rec.StopRuns)
	}
	var cleanup []uuid.UUID
	for _, c := range rec.CleanupTasks {
		cleanup = append(cleanup, c.TaskID)
	}
	if len(cleanup) != 2 || !contains(cleanup, over.Id) || !contains(cleanup, elsewhere.Id) {
		t.Errorf("cleanup = %v, want the canceled task and the task of another runner", cleanup)
	}
	if st, status := e.state(keptTask.Id); st != "active" || status != "running" {
		t.Errorf("the task whose run the runner listed = %s/%s", st, status)
	}
}

func TestRunnerConnectedSkipsTheCleanupOfATaskThatCameBack(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)

	back := e.started(project.Id)
	canceled := e.newTask(project.Id, "canceled")
	e.do(http.MethodPost, "/tasks/"+canceled.Id.String()+"/cancel", nil)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, canceled.Id)
	done := e.started(project.Id)
	e.exec("UPDATE tasks SET state = $1, step_key = NULL, step_status = NULL, current_run_id = NULL, runner_id = $2 WHERE id = $3", engine.StateDone, runner, done.Id)
	unbound := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = NULL WHERE id = $1", unbound.Id)
	other := e.runnerOf("r2", "b", 1, false)
	elsewhere := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", other, elsewhere.Id)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, back.Id)

	rec, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{
		PendingCleanups: []uuid.UUID{back.Id, canceled.Id, done.Id, unbound.Id, elsewhere.Id, uuid.New()},
	})
	if err != nil {
		t.Fatalf("RunnerConnected: %v", err)
	}
	if len(rec.SkipCleanups) != 1 || rec.SkipCleanups[0] != back.Id {
		t.Errorf("skipped clean-ups = %v, want only %s", rec.SkipCleanups, back.Id)
	}
	if len(rec.CleanupTasks) != 0 {
		t.Errorf("cleanup tasks = %v, want none", rec.CleanupTasks)
	}
}

func contains(list []uuid.UUID, id uuid.UUID) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

func TestRunnerConnectedResendsPendingChecks(t *testing.T) {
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
	runner := e.runnerOf("r1", "a", 1, true)
	e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
	e.tick()
	check := e.hub.checks[0].CheckID

	listed, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{Checks: []uuid.UUID{check}})
	if err != nil || len(listed.ResendChecks) != 0 {
		t.Errorf("a listed check was sent again: %v, %v", listed.ResendChecks, err)
	}
	missing, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
	if err != nil || len(missing.ResendChecks) != 1 || missing.ResendChecks[0].CheckID != check || missing.ResendChecks[0].PullRequestURL == "" {
		t.Errorf("resend = %+v, %v", missing.ResendChecks, err)
	}
}

func TestCleanupFinishedAndRunStarted(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)

	if err := e.svc.Reports().RunStarted(t.Context(), start.RunID, start.Lease); err != nil {
		t.Fatalf("RunStarted: %v", err)
	}
	if err := e.svc.Reports().RunStarted(t.Context(), start.RunID, start.Lease); err != nil {
		t.Fatalf("a repeated started frame: %v", err)
	}
	var state string
	var started *time.Time
	if err := e.pool.QueryRow(t.Context(), "SELECT state, started_at FROM runs WHERE id = $1", start.RunID).Scan(&state, &started); err != nil || state != "running" || started == nil {
		t.Errorf("run = %s %v, %v", state, started, err)
	}
	if err := e.svc.Reports().CleanupFinished(t.Context(), runner, task.Id, false); err != nil {
		t.Errorf("CleanupFinished: %v", err)
	}
	if err := e.svc.Reports().CleanupFinished(t.Context(), uuid.New(), uuid.New(), false); err != nil {
		t.Errorf("CleanupFinished of an unknown task: %v", err)
	}
	e.svc.Reports().RunnerDisconnected(t.Context(), runner)
}

// readTokenHash returns the stored hash of the read token of a run, nil when it has none.
func (e *schedEnv) readTokenHash(run uuid.UUID) []byte {
	e.t.Helper()
	var hash []byte
	if err := e.pool.QueryRow(e.t.Context(), "SELECT read_token_hash FROM runs WHERE id = $1", run).Scan(&hash); err != nil {
		e.t.Fatalf("read token hash: %v", err)
	}
	return hash
}

func TestStartOfARunStoresOnlyTheHashOfItsReadToken(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, start := e.running(project.Id)

	if !strings.HasPrefix(start.ReadToken, token.ReadPrefix) {
		t.Fatalf("read token of the start = %q, want the prefix %q", start.ReadToken, token.ReadPrefix)
	}
	hash := e.readTokenHash(start.RunID)
	if !token.Equal(start.ReadToken, hash) {
		t.Error("the stored hash is not the hash of the token of the start")
	}
	if strings.Contains(e.logs.String(), start.ReadToken) {
		t.Error("the read token is in the log")
	}
	if strings.Contains(start.Brief, start.ReadToken) {
		t.Error("the read token is in the brief")
	}

	// The token belongs to the run until it ends, then the server forgets it.
	e.finishRun(start.RunID, okResult("questions"))
	if got := e.readTokenHash(start.RunID); got != nil {
		t.Errorf("the hash of an ended run is still stored: %x", got)
	}
}

func TestRunnerWithoutReadAccessGetsNoReadToken(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	e.exec("UPDATE runners SET read_access = false WHERE id = $1", runner)
	_, start := e.running(project.Id)

	if start.ReadToken != "" {
		t.Errorf("read token = %q, want none", start.ReadToken)
	}
	if got := e.readTokenHash(start.RunID); got != nil {
		t.Errorf("a hash is stored: %x", got)
	}
}

func TestEveryRunHasItsOwnReadToken(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, first := e.running(project.Id)
	e.finishRun(first.RunID, `{"outcome":"failed-on-purpose"}`)
	if got := e.readTokenHash(first.RunID); got != nil {
		t.Errorf("the hash of an ended run is still stored: %x", got)
	}
	_, second := e.running(project.Id)
	if second.RunID == first.RunID || second.ReadToken == first.ReadToken {
		t.Errorf("two runs share a read token: %q", second.ReadToken)
	}
}

func TestLimitPauseNeedsOneCurrentResetMinute(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, first := e.running(project.Id)
	_, second := e.running(project.Id)
	_, third := e.running(project.Id)
	_, fourth := e.running(project.Id)
	now := e.clock.Now()
	reset := now.Add(9 * 24 * time.Hour).Truncate(time.Minute)
	short := now.Add(time.Hour).Truncate(time.Minute)
	reading := func(window string, at, observed time.Time) {
		e.exec(`INSERT INTO provider_account_limits(account_id,"window",left_percent,resets_at,observed_at)
			SELECT id,$1,40,$2,$3 FROM provider_accounts WHERE name='personal'
			ON CONFLICT (account_id,"window") DO UPDATE SET resets_at=$2,observed_at=$3`, window, at, observed)
	}
	hit := func(run engine.RunStart, at time.Time, want string) {
		t.Helper()
		if err := e.run(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &at}, run.RunID); err != nil {
			t.Fatal(err)
		}
		var window string
		var cutoff, deadline time.Time
		if err := e.pool.QueryRow(t.Context(), `SELECT coalesce(limit_window,''),hit_at,paused_until FROM limit_pauses WHERE account='personal'`).Scan(&window, &cutoff, &deadline); err != nil || window != want || cutoff.Sub(e.clock.Now()).Abs() > time.Microsecond || deadline.Sub(now.Add(engine.MaxLimitPause)).Abs() > time.Microsecond {
			t.Fatalf("pause = %q, %v, %v, %v, want %q at %v with original cap", window, cutoff, deadline, err, want, e.clock.Now())
		}
		e.clock.Advance(time.Minute)
	}
	reading("five_hour", reset.Add(53*time.Second), now)
	reading("week", reset, now.Add(-7*time.Hour))
	hit(first, reset, "five_hour")
	reading("five_hour", short, now)
	hit(second, short, "five_hour")
	reading("week", short, now)
	hit(third, short, "")
	reading("week", short.Add(time.Hour), now)
	hit(fourth, short.Add(time.Hour), "")
}

func TestLimitPauseOverlapAndExpiry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		previous  any
		remaining time.Duration
		want      string
	}{
		{"different windows", "week", time.Hour, ""},
		{"legacy pause", nil, time.Hour, ""},
		{"expired pause", "week", 0, "five_hour"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, project, _ := reportsEnv(t)
			_, start := e.running(project.Id)
			now := e.clock.Now()
			reset := now.Add(2 * time.Hour)
			e.exec(`INSERT INTO limit_pauses(account,agent_type,paused_until,limit_window)
				VALUES ('personal','claude',$1,$2)`, now.Add(tc.remaining), tc.previous)
			e.exec(`INSERT INTO provider_account_limits(account_id,"window",left_percent,resets_at,observed_at)
				SELECT id,'five_hour',0,$1,$2 FROM provider_accounts WHERE name='personal'`, reset, now)
			if err := e.run(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &reset}, start.RunID); err != nil {
				t.Fatal(err)
			}
			var window string
			if err := e.pool.QueryRow(t.Context(), `SELECT coalesce(limit_window,'') FROM limit_pauses WHERE account='personal'`).Scan(&window); err != nil || window != tc.want {
				t.Fatalf("window = %q, %v, want %q", window, err, tc.want)
			}
		})
	}
}
