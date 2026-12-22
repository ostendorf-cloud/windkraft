// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// repeats is a project whose workflow has a triage that may close a task as a
// duplicate, a triage approval and two steps that report.
type repeats struct {
	*schedEnv
	project gen.Project
}

func newRepeats(t *testing.T) *repeats {
	t.Helper()
	e := newSchedEnv(t)
	triage := agentStep("triage")
	triage["agent"] = map[string]any{"instruction": "Judge it.", "result_schema": "judgment"}
	triage["skip_for_user_tasks"] = true
	triage["outcomes"] = []map[string]any{{"key": "ok", "to": "next"}, {"key": "duplicate", "to": "canceled"}}
	approval := map[string]any{
		"key": "triage_approval", "name": "Triage approval", "type": "human", "human": map[string]any{"kind": "approval"},
		"skip_for_user_tasks": true, "outcomes": []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "canceled"}},
	}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{
		"name": "repeats", "steps": []map[string]any{triage, approval, agentStep("build"), agentStep("more")},
	}), http.StatusCreated)
	r := &repeats{schedEnv: e, project: e.project("shop", w.Id)}
	e.runnerOf("r1", "personal", 20, true)
	return r
}

// add inserts a task of an agent in a state.
func (r *repeats) add(title, state string) gen.Task {
	r.t.Helper()
	id := r.task(r.project.Id, state, "")
	r.exec("UPDATE tasks SET title = $2 WHERE id = $1", id, title)
	return r.getTask(id)
}

// startOf returns the newest run of a task, after the scheduler had its turn.
func (r *repeats) startOf(task gen.Task) engine.RunStart {
	r.t.Helper()
	r.tick()
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	for _, s := range slices.Backward(r.hub.starts) {
		if s.TaskID == task.Id {
			return s
		}
	}
	r.t.Fatalf("no run of %q started", task.Title)
	return engine.RunStart{}
}

// finish ends a run as a runner does whose task branch has no commit.
func (r *repeats) finish(run uuid.UUID, result string) {
	r.t.Helper()
	zero, pushed := 0, false
	if err := r.run(engine.RunFinished{ExitCode: &zero, Result: &result, Pushed: &pushed}, run); err != nil {
		r.t.Fatalf("RunFinished: %v", err)
	}
}

// reporter starts a task of a person, which skips the triage, on the step build.
func (r *repeats) reporter(title string) gen.Task {
	r.t.Helper()
	return decode[gen.Task](r.t, r.do(http.MethodPost, "/tasks", map[string]any{"project_id": r.project.Id, "title": title}), http.StatusCreated)
}

func (r *repeats) report(task gen.Task, number int, facts string) {
	r.t.Helper()
	r.finish(r.startOf(task).RunID, fmt.Sprintf(`{"outcome":"ok","comment":"Seen.","reports":[{"task_number":%d,"facts":%q}]}`, number, facts))
}

// duplicate ends the triage of a task with the outcome duplicate.
func (r *repeats) duplicate(task gen.Task, number int, facts string) {
	r.t.Helper()
	r.finish(r.startOf(task).RunID, fmt.Sprintf(`{"outcome":"duplicate","comment":"Known.","duplicate_of":{"task_number":%d,"facts":%q}}`, number, facts))
}

// notes returns the system comments of a task with a code.
func (r *repeats) notes(task gen.Task, code string) []string {
	r.t.Helper()
	list := decode[gen.CommentList](r.t, r.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments?limit=100", nil), http.StatusOK)
	out := []string{}
	for _, c := range list.Items {
		if c.Code != nil && *c.Code == code {
			out = append(out, c.Body)
		}
	}
	return out
}

func (r *repeats) count(task gen.Task) int {
	r.t.Helper()
	return r.getTask(task.Id).ReportCount
}

func (r *repeats) reopen(task gen.Task) gen.Task {
	r.t.Helper()
	return decode[gen.Task](r.t, r.do(http.MethodPost, "/tasks/"+task.Id.String()+"/reopen", nil), http.StatusOK)
}

func TestReportsCountOnceAndKeepEveryFact(t *testing.T) {
	t.Parallel()
	r := newRepeats(t)
	original := r.add("Deduplicate the plugin list", "backlog")
	task := r.reporter("Build the list")

	r.report(task, original.Number, "Seen in the brief.")
	r.report(task, original.Number, "Seen again after the review.")

	got := r.getTask(original.Id)
	if got.ReportCount != 2 || len(got.Reports) != 1 || got.Reports[0].Task.Id != task.Id || got.Reports[0].Duplicate {
		t.Fatalf("original = %d, %+v", got.ReportCount, got.Reports)
	}
	want := []string{
		fmt.Sprintf("#%d: Build the list\n\nSeen in the brief.", task.Number),
		fmt.Sprintf("#%d: Build the list\n\nSeen again after the review.", task.Number),
	}
	if notes := r.notes(original, engine.CodeReportedAgain); !slices.Equal(notes, want) {
		t.Errorf("facts = %q", notes)
	}
	added := fmt.Sprintf("#%d: Deduplicate the plugin list", original.Number)
	if notes := r.notes(task, engine.CodeReportAdded); !slices.Equal(notes, []string{added, added}) {
		t.Errorf("notes of the reporter = %q", notes)
	}
	list := decode[gen.TaskList](t, r.do(http.MethodGet, "/tasks", nil), http.StatusOK)
	if len(list.Items) != 2 {
		t.Fatalf("a report filed a task: %+v", list.Items)
	}
	for _, it := range list.Items {
		if want := map[uuid.UUID]int{original.Id: 2, task.Id: 1}[it.Id]; it.ReportCount != want {
			t.Errorf("report_count of %q in the list = %d, want %d", it.Title, it.ReportCount, want)
		}
	}
}

func TestSuggestionReportedAgainCreatesNoTask(t *testing.T) {
	t.Parallel()
	r := newRepeats(t)
	original := r.add("Retry a failed download", "backlog")
	task := r.reporter("Install the plugins")
	r.finish(r.startOf(task).RunID, fmt.Sprintf(`{"outcome":"ok","comment":"Seen.","reports":[{"task_number":%d}]}`, original.Number))
	if r.count(original) != 2 {
		t.Errorf("count = %d", r.count(original))
	}
	if notes := r.notes(original, engine.CodeReportedAgain); len(notes) != 1 || notes[0] != fmt.Sprintf("#%d: Install the plugins", task.Number) {
		t.Errorf("notes = %q", notes)
	}
}

func TestReportsThatCannotBeRecordedKeepTheFacts(t *testing.T) {
	t.Parallel()
	r := newRepeats(t)
	released := r.add("Fixed long ago", "done")
	r.exec("UPDATE tasks SET released_in = '1.0.0' WHERE id = $1", released.Id)
	task := r.reporter("Work")
	r.finish(r.startOf(task).RunID, fmt.Sprintf(
		`{"outcome":"ok","comment":"Seen.","reports":[{"task_number":999999,"facts":"one"},{"task_number":%d,"facts":"two"},{"task_number":%d,"facts":"three"}]}`,
		task.Number, released.Number))

	notes := r.notes(task, engine.CodeReportIgnored)
	for i, want := range []string{"does not exist.\n\none", "the task itself.\n\ntwo", "takes no repeats: it is released or its project is archived.\n\nthree"} {
		if i >= len(notes) || !strings.Contains(notes[i], want) {
			t.Errorf("notes = %q, want %d to hold %q", notes, i, want)
		}
	}
	if got := r.getTask(task.Id); stepOf(got) != "more" {
		t.Errorf("the result did not count: %s on %q", got.State, stepOf(got))
	}
	if r.count(released) != 1 {
		t.Errorf("count = %d", r.count(released))
	}
}

func TestWhichTasksTakeRepeats(t *testing.T) {
	t.Parallel()
	const day = "now() - interval '%d days'"
	for name, tt := range map[string]struct {
		state    string
		doneFor  int // days
		release  int // days ago a release was published, 0 for none
		released bool
		archived bool
		takes    bool
	}{
		"new":                            {state: "new", takes: true},
		"parked":                         {state: "backlog", takes: true},
		"active":                         {state: "active", takes: true},
		"needs attention":                {state: "needs_attention", takes: true},
		"rejected":                       {state: "canceled", takes: true},
		"done on day 6 without releases": {state: "done", doneFor: 6, takes: true},
		"done on day 8 without releases": {state: "done", doneFor: 8},
		"done after the last release":    {state: "done", doneFor: 30, release: 40, takes: true},
		"done before a release":          {state: "done", doneFor: 3, release: 1},
		"released in a version":          {state: "done", doneFor: 1, release: 40, released: true},
		"open in an archived project":    {state: "backlog", archived: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepeats(t)
			step := ""
			if tt.state == "active" || tt.state == "needs_attention" {
				step = "build"
			}
			id := r.task(r.project.Id, tt.state, step)
			r.exec(fmt.Sprintf("UPDATE tasks SET title = 'Add cursor pagination', state_changed_at = "+day+" WHERE id = $1", tt.doneFor), id)
			if tt.release > 0 {
				r.exec(fmt.Sprintf("INSERT INTO project_releases (project_id, version, published_at) VALUES ($1, '1.0.0', "+day+")", tt.release), r.project.Id)
			}
			if tt.released {
				r.exec("UPDATE tasks SET released_in = '1.0.0' WHERE id = $1", id)
			}
			if tt.archived {
				r.exec("UPDATE projects SET archived = true WHERE id = $1", r.project.Id)
			}
			open := r.similarTitles("Add cursor pagination", &r.project.Id)
			closed := decode[gen.SimilarTaskList](t, r.do(http.MethodGet, "/tasks/similar?closed=true&title=Add+cursor+pagination", nil), http.StatusOK)
			isOpen := tt.state != "done" && tt.state != "canceled" && !tt.archived
			if (len(open) == 1) != isOpen {
				t.Errorf("similar without closed = %q", open)
			}
			if (len(closed.Items) == 1) != tt.takes {
				t.Errorf("similar with closed = %+v, takes = %v", closed.Items, tt.takes)
			}
		})
	}
}

func TestTriageClosesADuplicateWithoutAPerson(t *testing.T) {
	t.Parallel()
	r := newRepeats(t)
	original := r.add("Deduplicate the plugin list", "backlog")
	again := r.add("Plugin list has duplicates", "new")
	r.duplicate(again, original.Number, "Two marketplaces list it.")

	got := r.getTask(again.Id)
	if got.State != "canceled" || got.DuplicateOf == nil || got.DuplicateOf.Id != original.Id || got.PendingRequest != nil {
		t.Fatalf("task = %s, %+v", got.State, got.DuplicateOf)
	}
	if !slices.Equal(got.Actions, []gen.TaskAction{gen.Reopen}) {
		t.Errorf("actions = %v", got.Actions)
	}
	if got.CancelReason == nil || *got.CancelReason != gen.CancelReasonDuplicate {
		t.Errorf("cancel reason = %v, want duplicate", got.CancelReason)
	}
	var requests int
	if err := r.pool.QueryRow(t.Context(), "SELECT count(*) FROM human_requests").Scan(&requests); err != nil || requests != 0 {
		t.Errorf("requests = %d, %v", requests, err)
	}
	first := r.getTask(original.Id)
	if first.ReportCount != 2 || len(first.Reports) != 1 || !first.Reports[0].Duplicate || first.Reports[0].Task.Id != again.Id {
		t.Errorf("original = %d, %+v", first.ReportCount, first.Reports)
	}
	if notes := r.notes(original, engine.CodeReportedAgain); len(notes) != 1 || !strings.HasSuffix(notes[0], "\n\nTwo marketplaces list it.") {
		t.Errorf("facts = %q", notes)
	}
	if notes := r.notes(again, engine.CodeClosedAsDuplicate); !slices.Equal(notes, []string{fmt.Sprintf("#%d: Deduplicate the plugin list", original.Number)}) {
		t.Errorf("notes = %q", notes)
	}
}

func TestTheOutcomeDuplicateNeedsItsOriginal(t *testing.T) {
	t.Parallel()
	for name, result := range map[string]string{
		"no duplicate_of": `{"outcome":"duplicate","comment":"Known."}`,
		"an unknown task": `{"outcome":"duplicate","comment":"Known.","duplicate_of":{"task_number":999999}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepeats(t)
			task := r.add("Again", "new")
			r.finish(r.startOf(task).RunID, result)
			got := r.getTask(task.Id)
			if got.State != "active" || stepOf(got) != "triage" || got.DuplicateOf != nil {
				t.Fatalf("task = %s on %q", got.State, stepOf(got))
			}
			if notes := r.notes(task, engine.CodeRunRepeated); len(notes) != 1 || !strings.Contains(notes[0], "duplicate_of") {
				t.Errorf("notes = %q", notes)
			}
		})
	}
}

func TestADuplicateLeadsToItsOriginal(t *testing.T) {
	t.Parallel()
	r := newRepeats(t)
	a, b := r.add("A", "new"), r.add("B", "backlog")
	reporter := r.reporter("Work")
	r.report(reporter, a.Number, "from the work")

	// A closes as a duplicate of B: its reports move there with their facts.
	r.duplicate(a, b.Number, "from A")
	if r.count(a) != 1 || r.count(b) != 3 {
		t.Fatalf("counts = %d, %d", r.count(a), r.count(b))
	}
	if notes := r.notes(b, engine.CodeReportedAgain); len(notes) != 2 || len(r.notes(a, engine.CodeReportedAgain)) != 0 {
		t.Errorf("facts of B = %q", notes)
	}

	// Naming the duplicate counts on its original.
	other := r.reporter("Other work")
	r.report(other, a.Number, "from the other work")
	if r.count(a) != 1 || r.count(b) != 4 {
		t.Errorf("counts = %d, %d", r.count(a), r.count(b))
	}

	// B cannot close as a duplicate of its own duplicate.
	r.exec("UPDATE tasks SET state = 'new' WHERE id = $1", b.Id)
	r.duplicate(b, a.Number, "back")
	if got := r.getTask(b.Id); got.State != "active" || got.DuplicateOf != nil {
		t.Errorf("B = %s, %+v", got.State, got.DuplicateOf)
	}

	// Closing the original moves the duplicates too: no chain forms.
	c := r.add("C", "backlog")
	r.duplicate(b, c.Number, "from B")
	got := r.getTask(a.Id)
	if got.DuplicateOf == nil || got.DuplicateOf.Id != c.Id || r.count(c) != 5 || r.count(b) != 1 {
		t.Errorf("A is a duplicate of %+v, counts = %d, %d", got.DuplicateOf, r.count(c), r.count(b))
	}
}

func TestReopenADuplicate(t *testing.T) {
	t.Parallel()
	r := newRepeats(t)
	original := r.add("Original", "backlog")
	again := r.add("Again", "new")
	r.duplicate(again, original.Number, "")

	got := r.reopen(again)
	if got.State != "active" || stepOf(got) != "triage_approval" || got.PendingRequest == nil || got.DuplicateOf != nil || got.RunnerId != nil {
		t.Fatalf("task = %s on %q, %+v", got.State, stepOf(got), got.DuplicateOf)
	}
	if r.count(original) != 1 {
		t.Errorf("count = %d", r.count(original))
	}
	if notes := r.notes(again, engine.CodeReopened); len(notes) != 1 || notes[0] == "" {
		t.Errorf("notes = %q", notes)
	}
	expectProblem(t, r.do(http.MethodPost, "/tasks/"+again.Id.String()+"/reopen", nil), http.StatusConflict, gen.ErrorCode("invalid_state"))

	decode[gen.Task](t, r.do(http.MethodPost, "/tasks/"+again.Id.String()+"/cancel", nil), http.StatusOK)
	r.exec("UPDATE projects SET archived = true WHERE id = $1", r.project.Id)
	expectProblem(t, r.do(http.MethodPost, "/tasks/"+again.Id.String()+"/reopen", nil), http.StatusConflict, gen.ErrorCode("invalid_state"))
}

func TestADuplicateThatOthersNeedStaysOpen(t *testing.T) {
	t.Parallel()
	for name, keep := range map[string]func(r *repeats, task gen.Task){
		"others wait for it": func(r *repeats, task gen.Task) {
			r.exec("INSERT INTO task_dependencies (task_id, blocked_by_id, created_by) VALUES ($1, $2, 'user')", r.add("Waits", "backlog").Id, task.Id)
		},
		"it has a pull request": func(r *repeats, task gen.Task) {
			r.exec("UPDATE tasks SET pull_request_url = 'https://github.com/example/shop/pull/3' WHERE id = $1", task.Id)
		},
		"its branch is pushed": func(r *repeats, task gen.Task) {
			r.exec("UPDATE tasks SET branch_pushed = true WHERE id = $1", task.Id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepeats(t)
			original := r.add("Original", "backlog")
			again := r.add("Again", "new")
			keep(r, again)
			r.duplicate(again, original.Number, "")

			got := r.getTask(again.Id)
			if got.State != "active" || stepOf(got) != "triage_approval" || got.DuplicateOf != nil || r.count(original) != 1 {
				t.Fatalf("task = %s on %q, count %d", got.State, stepOf(got), r.count(original))
			}
			if notes := r.notes(again, engine.CodeDuplicateNotClosed); len(notes) != 1 {
				t.Errorf("notes = %q", notes)
			}
		})
	}
}

func TestATriageIgnoresReports(t *testing.T) {
	t.Parallel()
	r := newRepeats(t)
	original := r.add("Original", "backlog")
	task := r.add("Judged", "new")
	r.finish(r.startOf(task).RunID, fmt.Sprintf(`{"outcome":"ok","comment":"Fine.","reports":[{"task_number":%d}],"duplicate_of":{"task_number":%d}}`, original.Number, original.Number))
	if notes := r.notes(task, engine.CodeWorkIgnored); len(notes) != 1 || r.count(original) != 1 {
		t.Errorf("notes = %q, count = %d", notes, r.count(original))
	}
	if got := r.getTask(task.Id); got.DuplicateOf != nil || stepOf(got) != "triage_approval" {
		t.Errorf("task = %s on %q", got.State, stepOf(got))
	}
}
