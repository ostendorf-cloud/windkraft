// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestComments(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.newTask(project.Id, "t")
	path := "/tasks/" + task.Id.String() + "/comments"

	var created []uuid.UUID
	for _, body := range []string{"one", "two", "three"} {
		c := decode[gen.Comment](t, e.do(http.MethodPost, path, map[string]any{"body": body}), http.StatusCreated)
		if c.Kind != gen.CommentKind("comment") || c.User == nil || c.User.GithubLogin != "tester" || c.Body != body || c.TaskId != task.Id {
			t.Fatalf("comment = %+v", c)
		}
		created = append(created, c.Id)
	}

	t.Run("oldest first across pages", func(t *testing.T) {
		var seen []uuid.UUID
		cursor := ""
		pages := 0
		for range 10 {
			target := path + "?limit=2"
			if cursor != "" {
				target += "&cursor=" + cursor
			}
			list := decode[gen.CommentList](t, e.do(http.MethodGet, target, nil), http.StatusOK)
			pages++
			for _, c := range list.Items {
				seen = append(seen, c.Id)
			}
			if list.NextCursor == nil {
				break
			}
			cursor = *list.NextCursor
		}
		if pages != 2 || !slices.Equal(seen, created) {
			t.Errorf("pages = %d, order = %v, want %v", pages, seen, created)
		}
	})
	t.Run("results and system notes are comments too", func(t *testing.T) {
		started := e.started(project.Id)
		e.outcome(started.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions", Comment: "Found nothing."})
		list := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+started.Id.String()+"/comments", nil), http.StatusOK)
		if len(list.Items) != 1 || list.Items[0].Kind != gen.CommentKind("result") || list.Items[0].User != nil ||
			list.Items[0].StepKey == nil || *list.Items[0].StepKey != "research" || *list.Items[0].Outcome != "no_questions" || list.Items[0].Body != "Found nothing." {
			t.Errorf("comments = %+v", list.Items)
		}
	})
	t.Run("errors", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodGet, "/tasks/"+uuid.NewString()+"/comments", nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPost, "/tasks/"+uuid.NewString()+"/comments", map[string]any{"body": "x"}), http.StatusNotFound, gen.NotFound)
		p := expectProblem(t, e.do(http.MethodPost, path, map[string]any{"body": ""}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "body", gen.TooShort)
		expectProblem(t, e.do(http.MethodGet, path+"?cursor=bad", nil), http.StatusBadRequest, gen.ValidationFailed)
	})
}

func TestInbox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	empty := decode[gen.InboxList](t, e.do(http.MethodGet, "/inbox", nil), http.StatusOK)
	if len(empty.Items) != 0 || empty.Total != 0 || empty.NextCursor != nil {
		t.Fatalf("empty inbox = %+v", empty)
	}

	// Three tasks wait on a person, one needs attention, one runs.
	waiting := func(title, priority string) gen.Task {
		task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": title, "priority": priority}), http.StatusCreated)
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
		e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
		return task
	}
	low := waiting("low", "low")
	urgent := waiting("urgent", "urgent")
	normalOld := waiting("normal old", "normal")
	normalNew := waiting("normal new", "normal")
	attention := e.started(project.Id)
	e.apply(attention.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed"})
	e.started(project.Id)

	var order []uuid.UUID
	cursor := ""
	pagesSeen := 0
	for range 10 {
		target := "/inbox?limit=2"
		if cursor != "" {
			target += "&cursor=" + cursor
		}
		list := decode[gen.InboxList](t, e.do(http.MethodGet, target, nil), http.StatusOK)
		pagesSeen++
		if list.Total != 5 {
			t.Errorf("total = %d", list.Total)
		}
		for _, it := range list.Items {
			order = append(order, it.Task.Id)
			switch it.Task.Id {
			case attention.Id:
				if it.Reason != gen.InboxReasonNeedsAttention || it.HumanKind != nil || it.Task.AttentionReason == nil {
					t.Errorf("attention item = %+v", it)
				}
			default:
				if it.Reason != gen.InboxReasonHumanStep || it.HumanKind == nil || *it.HumanKind != gen.Approval {
					t.Errorf("human item = %+v", it)
				}
			}
			if it.ProjectName != "shop" || it.WaitingSince.IsZero() {
				t.Errorf("item = %+v", it)
			}
		}
		if list.NextCursor == nil {
			break
		}
		cursor = *list.NextCursor
	}
	if pagesSeen != 3 {
		t.Errorf("pages = %d", pagesSeen)
	}
	// Highest priority first, then the longest waiting.
	if order[0] != urgent.Id || order[len(order)-1] != low.Id {
		t.Errorf("order = %v", order)
	}
	idx := func(id uuid.UUID) int { return slices.Index(order, id) }
	if idx(normalOld.Id) > idx(normalNew.Id) {
		t.Errorf("the longer waiting task is not first: %v", order)
	}
	if idx(attention.Id) < 1 || idx(attention.Id) > 3 {
		t.Errorf("the attention task is not among the normal ones: %v", order)
	}
	expectProblem(t, e.do(http.MethodGet, "/inbox?cursor=nope", nil), http.StatusBadRequest, gen.ValidationFailed)
}

func TestBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, project := e.taskFlow()
	other := e.project("other", w.Id)

	for range 3 {
		e.newTask(project.Id, "new")
	}
	e.newTask(other.Id, "elsewhere")
	parked := e.newTask(project.Id, "parked")
	e.do(http.MethodPost, "/tasks/"+parked.Id.String()+"/defer", nil)
	for range 52 {
		task := e.started(project.Id)
		_ = task
	}
	attention := e.started(project.Id)
	e.apply(attention.Id, engine.Command{Kind: engine.CmdAttention, Reason: "stopped"})
	gone := e.newTask(project.Id, "gone")
	e.do(http.MethodPost, "/tasks/"+gone.Id.String()+"/cancel", nil)

	board := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board", nil), http.StatusOK)
	if board.ProjectId != project.Id || board.WorkflowId != w.Id {
		t.Errorf("board = %+v", board)
	}
	var keys []string
	cols := map[string]gen.BoardColumn{}
	for _, c := range board.Columns {
		keys = append(keys, string(c.Kind)+":"+c.Key)
		cols[c.Key] = c
	}
	want := []string{"state:backlog", "state:new", "step:research", "step:answers", "step:approve", "step:ready", "step:build", "state:needs_attention", "state:done", "state:canceled"}
	if !slices.Equal(keys, want) {
		t.Errorf("columns = %v, want %v", keys, want)
	}
	if cols["new"].Count != 3 || cols["backlog"].Count != 1 || cols["canceled"].Count != 1 || cols["needs_attention"].Count != 1 || cols["done"].Count != 0 {
		t.Errorf("state counts = %d %d %d %d", cols["new"].Count, cols["backlog"].Count, cols["canceled"].Count, cols["needs_attention"].Count)
	}
	research := cols["research"]
	if research.Count != 52 || len(research.Tasks) != 50 || research.Name == nil || *research.Name != "Research" || research.StepType == nil || *research.StepType != gen.StepTypeAgent {
		t.Errorf("research column = count %d, tasks %d, name %v", research.Count, len(research.Tasks), research.Name)
	}
	if cols["new"].Name != nil || cols["new"].StepType != nil || len(cols["done"].Tasks) != 0 {
		t.Errorf("state columns = %+v %+v", cols["new"], cols["done"])
	}
	if got := cols["needs_attention"].Tasks[0]; got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("stopped") {
		t.Errorf("attention task = %+v", got)
	}
	expectProblem(t, e.do(http.MethodGet, "/projects/"+uuid.NewString()+"/board", nil), http.StatusNotFound, gen.NotFound)
}

func TestScheduler(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	initial := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK)
	if initial.Paused || len(initial.AgentTypes) != 1 || initial.AgentTypes[0].Slots != 0 || initial.Waiting != 0 || initial.LimitPauses == nil {
		t.Errorf("initial = %+v", initial)
	}

	e.started(project.Id)
	e.started(project.Id)
	paused := decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	if !paused.Paused || paused.Waiting != 2 {
		t.Errorf("paused = %+v", paused)
	}
	var stored bool
	if err := e.pool.QueryRow(t.Context(), "SELECT scheduler_paused FROM settings").Scan(&stored); err != nil || !stored {
		t.Errorf("stored = %v, %v", stored, err)
	}
	resumed := decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": false}), http.StatusOK)
	if resumed.Paused {
		t.Errorf("resumed = %+v", resumed)
	}
	expectProblem(t, e.do(http.MethodPatch, "/scheduler", map[string]any{}), http.StatusBadRequest, gen.ValidationFailed)
}

func TestReplacingAWorkflowMovesTasksOnRemovedSteps(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, project := e.taskFlow()
	onResearch := e.started(project.Id)
	onBuild := e.started(project.Id)
	e.outcome(onBuild.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})

	steps := []map[string]any{agentStep("research", "claude-sonnet"), agentStep("extra", "claude-sonnet")}
	decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), map[string]any{"name": "flow", "version": w.Version, "steps": steps}), http.StatusOK)

	if got := e.getTask(onResearch.Id); got.State != gen.TaskState("active") {
		t.Errorf("task on a kept step = %+v", got)
	}
	got := e.getTask(onBuild.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("step_missing") {
		t.Errorf("task on a removed step = %+v", got)
	}

	// A project that switches to another workflow does the same.
	other := e.workflow("other", "claude-sonnet", "only")
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"workflow_id": other.Id}), http.StatusOK)
	if got := e.getTask(onResearch.Id); got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("step_missing") {
		t.Errorf("task after the switch = %+v", got)
	}
}
