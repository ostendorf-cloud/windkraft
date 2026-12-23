// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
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

	// The orchestrator is on and asks before it approves a plan: its failure
	// waits with it, the approvals wait for a person.
	e.orchestratorToken()
	e.planAuthority("ask")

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
	// The longest waiting is a time, and the clock can step back between two tasks.
	for id, minutes := range map[uuid.UUID]int{normalOld.Id: 2, normalNew.Id: 1} {
		e.exec("UPDATE tasks SET step_entered_at = now() - make_interval(mins => $2) WHERE id = $1", id, minutes)
	}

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
			if it.ProjectName == nil || *it.ProjectName != "shop" || it.WaitingSince.IsZero() {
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
	expectProblem(t, e.do(http.MethodGet, "/inbox?audience=nope", nil), http.StatusBadRequest, gen.ValidationFailed)
	for audience, count := range map[string]int{"person": 4, "orchestrator": 1, "all": 5} {
		page := decode[gen.InboxList](t, e.do(http.MethodGet, "/inbox?limit=1&audience="+audience, nil), http.StatusOK)
		if page.Total != count || len(page.Items) != 1 || (page.NextCursor != nil) != (count > 1) {
			t.Fatalf("%s page = %+v", audience, page)
		}
		if audience != "all" && string(page.Items[0].Audience) != audience {
			t.Errorf("%s item = %+v", audience, page.Items[0])
		}
	}
	path := "/tasks/" + attention.Id.String() + "/pass-on"
	body := gen.TaskPassOn{Reason: "Sign in on the host."}
	got := decode[gen.Task](t, e.do(http.MethodPost, path, body), http.StatusOK)
	if got.AttentionAudience == nil || *got.AttentionAudience != "person" || got.PassedOnReason == nil ||
		*got.PassedOnReason != body.Reason || got.AttentionReason == nil || *got.AttentionReason != "run_failed" {
		t.Fatalf("escalation = %+v", got)
	}
	expectProblem(t, e.do(http.MethodPost, path, body), http.StatusConflict, gen.InvalidState)
	orchestrators := decode[gen.InboxList](t, e.do(http.MethodGet, "/inbox?audience=orchestrator", nil), http.StatusOK)
	if orchestrators.Total != 0 || len(orchestrators.Items) != 0 {
		t.Errorf("remaining items of the orchestrator = %+v", orchestrators)
	}
	e.apply(attention.Id, engine.Command{Kind: engine.CmdRetry})
	e.apply(attention.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed"})
	if next := e.getTask(attention.Id); next.PassedOnReason != nil || next.AttentionAudience == nil || *next.AttentionAudience != "orchestrator" {
		t.Fatalf("next failure = %+v", next)
	}
}

func TestInboxDone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	empty := decode[gen.InboxDoneList](t, e.do(http.MethodGet, "/inbox/done", nil), http.StatusOK)
	if len(empty.Items) != 0 || empty.Total != 0 || empty.NextCursor != nil {
		t.Fatalf("empty list = %+v", empty)
	}

	// Three tasks finished at different times. One of them finished before the
	// others were created, so the order is the one of the finish and not of the id.
	first, second, third := e.task(project.Id, "done", ""), e.task(project.Id, "done", ""), e.task(project.Id, "done", "")
	for i, id := range []uuid.UUID{second, first, third} {
		e.exec("UPDATE tasks SET state_changed_at = now() - make_interval(hours => $2) WHERE id = $1", id, 3-i)
	}
	waiting := e.started(project.Id)
	e.outcome(waiting.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})

	var order []uuid.UUID
	cursor := ""
	for range 5 {
		target := "/inbox/done?limit=2"
		if cursor != "" {
			target += "&cursor=" + cursor
		}
		list := decode[gen.InboxDoneList](t, e.do(http.MethodGet, target, nil), http.StatusOK)
		if list.Total != 3 {
			t.Errorf("total = %d", list.Total)
		}
		for _, it := range list.Items {
			order = append(order, it.Task.Id)
			if it.ProjectName != "shop" || it.DoneAt.IsZero() || it.Task.State != gen.TaskState("done") {
				t.Errorf("item = %+v", it)
			}
		}
		if list.NextCursor == nil {
			break
		}
		cursor = *list.NextCursor
	}
	if !slices.Equal(order, []uuid.UUID{third, first, second}) {
		t.Errorf("order = %v, want %v", order, []uuid.UUID{third, first, second})
	}

	// The finished tasks do not count in the inbox.
	inbox := decode[gen.InboxList](t, e.do(http.MethodGet, "/inbox", nil), http.StatusOK)
	if inbox.Total != 1 || inbox.Items[0].Task.Id != waiting.Id {
		t.Errorf("inbox = %+v", inbox)
	}

	rec := e.do(http.MethodPost, "/tasks/"+first.String()+"/acknowledge", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("acknowledge = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, "/tasks/"+first.String()+"/acknowledge", nil); rec.Code != http.StatusNoContent {
		t.Errorf("a second acknowledge = %d", rec.Code)
	}
	list := decode[gen.InboxDoneList](t, e.do(http.MethodGet, "/inbox/done", nil), http.StatusOK)
	if list.Total != 2 || len(list.Items) != 2 || list.Items[0].Task.Id != third || list.Items[1].Task.Id != second {
		t.Errorf("list after acknowledge = %+v", list)
	}

	expectProblem(t, e.do(http.MethodPost, "/tasks/"+waiting.Id.String()+"/acknowledge", nil), http.StatusConflict, gen.InvalidState)
	expectProblem(t, e.do(http.MethodPost, "/tasks/"+uuid.NewString()+"/acknowledge", nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodGet, "/inbox/done?cursor=nope", nil), http.StatusBadRequest, gen.ValidationFailed)

	if rec := e.do(http.MethodPost, "/inbox/done/acknowledge", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("acknowledge all = %d: %s", rec.Code, rec.Body.String())
	}
	list = decode[gen.InboxDoneList](t, e.do(http.MethodGet, "/inbox/done", nil), http.StatusOK)
	if len(list.Items) != 0 || list.Total != 0 {
		t.Errorf("list after acknowledge all = %+v", list)
	}
}

// A task that becomes done tells the open apps about the inbox, so the section
// "Done" grows without a reload.
func TestFinishedTaskPublishesInbox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.project("shop", e.workflow("one", "build").Id)
	task := e.started(project.Id)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch := e.bus.Subscribe(ctx)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "ok"})
	if got := e.getTask(task.Id); got.State != gen.TaskState("done") {
		t.Fatalf("state = %s", got.State)
	}
	for {
		select {
		case ev := <-ch:
			if ev.Kind == events.KindInbox && ev.TaskID != nil && *ev.TaskID == task.Id {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no inbox event for the finished task")
		}
	}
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

func TestBoardOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	for _, state := range []string{"needs_attention", "done", "canceled"} {
		create := func(priority, step string) uuid.UUID {
			id := e.task(project.Id, state, step)
			e.exec("UPDATE tasks SET priority = $2 WHERE id = $1", id, priority)
			return id
		}
		// The order of creation differs from the order of the priorities and of the steps.
		low := create("low", "build")
		normalFirst := create("normal", "build")
		normalSecond := create("normal", "research")
		normalThird := create("normal", "build")
		urgent := create("urgent", "")

		board := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board", nil), http.StatusOK)
		i := slices.IndexFunc(board.Columns, func(c gen.BoardColumn) bool { return c.Key == state })
		if i < 0 {
			t.Fatalf("no column %s", state)
		}
		var got []uuid.UUID
		for _, task := range board.Columns[i].Tasks {
			got = append(got, task.Id)
		}
		if want := []uuid.UUID{urgent, normalFirst, normalSecond, normalThird, low}; !slices.Equal(got, want) {
			t.Errorf("%s order = %v, want %v", state, got, want)
		}
	}
}

func TestScheduler(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	initial := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK)
	if initial.Paused || len(initial.AgentTypes) != 4 || initial.AgentTypes[0].Slots != 0 || initial.Waiting != 0 || initial.LimitPauses == nil {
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

	steps := []map[string]any{agentStep("research"), agentStep("extra")}
	decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), map[string]any{"name": "flow", "version": w.Version, "steps": steps}), http.StatusOK)

	if got := e.getTask(onResearch.Id); got.State != gen.TaskState("active") {
		t.Errorf("task on a kept step = %+v", got)
	}
	got := e.getTask(onBuild.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("step_missing") {
		t.Errorf("task on a removed step = %+v", got)
	}

	// A project that switches to another workflow does the same.
	other := e.workflow("other", "only")
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"workflow_id": other.Id}), http.StatusOK)
	if got := e.getTask(onResearch.Id); got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("step_missing") {
		t.Errorf("task after the switch = %+v", got)
	}
}
