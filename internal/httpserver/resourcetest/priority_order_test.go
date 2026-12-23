// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// ranBefore gives a task a finished session, as a task that ran before.
func (e *schedEnv) ranBefore(task uuid.UUID) {
	e.t.Helper()
	e.exec(`WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT $1, 'build', 'Build', id, 'personal', 'claude', '' FROM runners LIMIT 1 RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at) SELECT id, 1, 'succeeded', now(), now() FROM s`, task)
}

type placed struct {
	// group is the number of the group of the project, 0 is a project
	// without a group.
	group    int
	priority string
	session  bool
}

// TestSchedulerStartsByPriorityGroupAndPriority names the tasks oldest first
// and the order in which they start, with four groups.
func TestSchedulerStartsByPriorityGroupAndPriority(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		tasks  []placed
		remove int
		want   []int
	}{
		{name: "a better group goes first although younger", tasks: []placed{{group: 2, priority: "normal"}, {group: 1, priority: "normal"}}, want: []int{1, 0}},
		{name: "high in 4 is level with normal in 3, the older one first", tasks: []placed{{group: 3, priority: "normal"}, {group: 4, priority: "high"}}, want: []int{0, 1}},
		{name: "high in 4 is level with normal in 3, the older one first, turned", tasks: []placed{{group: 4, priority: "high"}, {group: 3, priority: "normal"}}, want: []int{0, 1}},
		{name: "level, the one with a session first", tasks: []placed{{group: 4, priority: "high"}, {group: 3, priority: "normal", session: true}}, want: []int{1, 0}},
		{name: "level, the one with a session first, turned", tasks: []placed{{group: 3, priority: "normal"}, {group: 4, priority: "high", session: true}}, want: []int{1, 0}},
		{name: "low in 1 is level with normal in 2", tasks: []placed{{group: 2, priority: "normal"}, {group: 1, priority: "low"}, {group: 3, priority: "normal"}}, want: []int{0, 1, 2}},
		{name: "low in 1 goes before normal in 3", tasks: []placed{{group: 3, priority: "normal"}, {group: 1, priority: "low"}}, want: []int{1, 0}},
		{name: "urgent in the last group goes before high in 1", tasks: []placed{{group: 1, priority: "high"}, {group: 4, priority: "urgent"}}, want: []int{1, 0}},
		{name: "urgent is one place for every group", tasks: []placed{{group: 4, priority: "urgent"}, {group: 1, priority: "urgent"}}, want: []int{0, 1}},
		{name: "no group stands behind group 3", tasks: []placed{{group: 0, priority: "normal"}, {group: 3, priority: "normal"}}, want: []int{1, 0}},
		{name: "no group is level with the last group", tasks: []placed{{group: 0, priority: "normal"}, {group: 4, priority: "normal"}}, want: []int{0, 1}},
		{name: "no group is level with the last group, turned", tasks: []placed{{group: 4, priority: "normal"}, {group: 0, priority: "normal"}}, want: []int{0, 1}},
		{name: "a removed group leaves its project in the last one", tasks: []placed{{group: 1, priority: "normal"}, {group: 4, priority: "normal"}, {group: 3, priority: "normal"}}, remove: 1, want: []int{2, 0, 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			e.runnerOf("r1", "personal", 10, true)
			var groups []gen.PriorityGroup
			projects := []gen.Project{e.project("loose", w.Id)}
			for n := 1; n <= 4; n++ {
				g := e.group("group " + strconv.Itoa(n))
				p := e.project("p"+strconv.Itoa(n), w.Id)
				e.putInGroup(p.Id, &g.Id)
				groups, projects = append(groups, g), append(projects, p)
			}
			var tasks []gen.Task
			for _, spec := range tc.tasks {
				task := e.taskOfPriority(projects[spec.group].Id, "t", spec.priority)
				e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
				if spec.session {
					e.ranBefore(task.Id)
				}
				tasks = append(tasks, task)
			}
			e.oldestFirst(tasks...)
			if tc.remove > 0 {
				rec := e.do(http.MethodDelete, "/priority-groups/"+groups[tc.remove-1].Id.String(), nil)
				if rec.Code != http.StatusNoContent {
					t.Fatalf("delete = %d", rec.Code)
				}
			}
			e.tick()
			want := []int64{}
			for _, i := range tc.want {
				want = append(want, int64(tasks[i].Number))
			}
			if got := e.hub.started(); !slices.Equal(got, want) {
				t.Errorf("started = %v, want %v", got, want)
			}
		})
	}
}

func TestSchedulerReleasesAQueueByPriorityGroup(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "gated", "steps": []map[string]any{
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		agentStep("build"),
	}}), http.StatusCreated)
	e.runnerOf("r1", "personal", 1, true)
	first, second := e.group("first"), e.group("second")
	better, worse := e.project("better", w.Id), e.project("worse", w.Id)
	e.putInGroup(better.Id, &first.Id)
	e.putInGroup(worse.Id, &second.Id)

	older := e.taskOfPriority(worse.Id, "older", "normal")
	younger := e.taskOfPriority(better.Id, "younger", "normal")
	for _, task := range []gen.Task{older, younger} {
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	}
	e.oldestFirst(older, younger)
	e.tick()
	e.tick()

	if got := e.hub.started(); !slices.Equal(got, []int64{int64(younger.Number)}) {
		t.Errorf("started = %v, want the task of the first group #%d", got, younger.Number)
	}
	if key := e.getTask(older.Id).StepKey; key == nil || *key != "ready" {
		t.Errorf("the task without a slot left the queue: %v", key)
	}
}

// The cursor of the waiting list carries the place: pages of two neither skip
// nor repeat a task, with equal and with different places.
func TestWaitingTasksPageByPlace(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	first, second := e.group("first"), e.group("second")
	a, b := e.project("a", w.Id), e.project("b", w.Id)
	e.putInGroup(a.Id, &first.Id)
	e.putInGroup(b.Id, &second.Id)

	var tasks []gen.Task
	for _, spec := range []struct {
		project  uuid.UUID
		priority string
	}{
		{b.Id, "low"},
		{a.Id, "normal"},
		{b.Id, "normal"},
		{a.Id, "low"},
		{a.Id, "normal"},
		{b.Id, "high"},
		{b.Id, "urgent"},
		{a.Id, "high"},
		{a.Id, "urgent"},
	} {
		task := e.taskOfPriority(spec.project, "t", spec.priority)
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
		tasks = append(tasks, task)
	}
	e.oldestFirst(tasks...)

	q := sqlcgen.New(e.pool)
	cursor := sqlcgen.ListWaitingTasksParams{AfterPlace: -2, AfterCreated: time.Time{}, PageSize: 2}
	var got []int
	for range len(tasks) {
		rows, err := q.ListWaitingTasks(t.Context(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			break
		}
		for _, r := range rows {
			got = append(got, int(r.Number))
		}
		last := rows[len(rows)-1]
		cursor.AfterPlace, cursor.AfterNotRan, cursor.AfterCreated, cursor.AfterID = last.Place, last.NotRan, last.CreatedAt, last.ID
	}
	want := []int{}
	// Urgent, then high in 1, then normal in 1 level with high in 2, then low
	// in 1 level with normal in 2, then low in 2.
	for _, i := range []int{6, 8, 7, 1, 4, 5, 2, 3, 0} {
		want = append(want, tasks[i].Number)
	}
	if !slices.Equal(got, want) {
		t.Errorf("pages = %v, want %v", got, want)
	}
}

func TestInboxOrdersByPriorityGroup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, a := e.taskFlow()
	b := e.project("lib", w.Id)
	first, second := e.group("first"), e.group("second")
	e.putInGroup(a.Id, &first.Id)
	e.putInGroup(b.Id, &second.Id)

	// The longest waiting first.
	specs := []struct {
		project  uuid.UUID
		priority string
	}{
		{b.Id, "normal"}, {a.Id, "low"}, {b.Id, "high"}, {a.Id, "normal"}, {b.Id, "urgent"},
	}
	var tasks []gen.Task
	for i, spec := range specs {
		task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": spec.project, "title": "t", "priority": spec.priority}), http.StatusCreated)
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
		e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed"})
		e.exec("UPDATE tasks SET attention_at = now() - make_interval(mins => $2::int) WHERE id = $1", task.Id, len(specs)-i)
		tasks = append(tasks, task)
	}

	pageCount, got := pages(t, e, "/inbox", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.InboxList](t, rec, http.StatusOK)
		var ids []string
		for _, it := range list.Items {
			ids = append(ids, it.Task.Id.String())
		}
		return ids, list.NextCursor
	})
	want := []string{}
	// Urgent, then high in 2 level with normal in 1, then normal in 2 level
	// with low in 1.
	for _, i := range []int{4, 2, 3, 0, 1} {
		want = append(want, tasks[i].Id.String())
	}
	if pageCount != 3 || !slices.Equal(got, want) {
		t.Errorf("%d pages = %v, want %v", pageCount, got, want)
	}
}

// A proposal stands with its task. One without a task counts as a task with the
// priority normal of a project without a group, so as one of the last group.
func TestInboxPlacesProposalsByPriorityGroup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, a := e.taskFlow()
	b := e.project("lib", w.Id)
	first, second := e.group("first"), e.group("second")
	e.putInGroup(a.Id, &first.Id)
	e.putInGroup(b.Id, &second.Id)
	create := func(project uuid.UUID, priority string) gen.Task {
		return decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project, "title": "t", "priority": priority}), http.StatusCreated)
	}
	// A proposal about a task that does not wait, and one without a task.
	propose := func(task *uuid.UUID, minutes int) string {
		var id uuid.UUID
		if err := e.pool.QueryRow(t.Context(), `INSERT INTO orchestrator_log (source, key, operation, task_id, request, dedupe, reason, state, created_at)
			VALUES ('external', 'k', 'op', $1, '{}', uuidv7()::text::bytea, 'r', 'proposed', now() - make_interval(mins => $2::int)) RETURNING id`, task, minutes).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	waiting := func(project uuid.UUID, priority string, minutes int) string {
		task := create(project, priority)
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
		e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed"})
		e.exec("UPDATE tasks SET attention_at = now() - make_interval(mins => $2::int) WHERE id = $1", task.Id, minutes)
		return task.Id.String()
	}
	low := create(a.Id, "low").Id
	normalInLast := waiting(b.Id, "normal", 1)
	highInLast := waiting(b.Id, "high", 1)
	ofLow := propose(&low, 2)
	ofNone := propose(nil, 3)

	pageCount, got := pages(t, e, "/inbox", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.InboxList](t, rec, http.StatusOK)
		var ids []string
		for _, it := range list.Items {
			ids = append(ids, it.Id.String())
		}
		return ids, list.NextCursor
	})
	// High in 2 comes first. Low in 1, the task without a group and normal in 2
	// are level, so the longest waiting of them leads.
	want := []string{highInLast, ofNone, ofLow, normalInLast}
	if pageCount != 2 || !slices.Equal(got, want) {
		t.Errorf("%d pages = %v, want %v", pageCount, got, want)
	}
}
