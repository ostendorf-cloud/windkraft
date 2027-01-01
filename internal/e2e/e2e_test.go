// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

const (
	pullRequest = "https://github.com/example/shop/pull/7"

	questionsResult = `{"outcome":"questions","comment":"One question.","questions":[{"id":"q1","title":"Paging","body":"Which kind?","recommended":"cursor"}]}`
	planResult      = `{"outcome":"planned","comment":"Plan ready.","description":"## Plan\n\n1. Add the cursor."}`
	namedPlanResult = `{"outcome":"planned","comment":"Plan ready.","description":"## Plan\n\n1. Add the cursor.","branch":"feat/some-change"}`
	openedResult    = `{"outcome":"opened","comment":"Opened.","pull_request_url":"` + pullRequest + `"}`
)

// events collects the names of the events of the stream.
type events struct {
	mu   sync.Mutex
	seen map[string]int
}

func (e *events) has(kind string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seen[kind] > 0
}

// watchEvents opens the event stream of the API and collects event names.
func (w *world) watchEvents() *events {
	w.t.Helper()
	ev := &events{seen: map[string]int{}}
	ctx, cancel := context.WithCancel(context.WithoutCancel(w.t.Context()))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.base()+"/events", nil)
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.AddCookie(&http.Cookie{Name: "__Host-session", Value: "test"}) //nolint:gosec // A test cookie.
	resp, err := http.DefaultClient.Do(req)                            //nolint:bodyclose // The reader goroutine closes the body.
	if err != nil {
		cancel()
		w.t.Fatalf("open the event stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		cancel()
		w.t.Fatalf("event stream status = %d", resp.StatusCode)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = resp.Body.Close() }()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if kind, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				ev.mu.Lock()
				ev.seen[kind]++
				ev.mu.Unlock()
			}
		}
	}()
	w.t.Cleanup(func() { cancel(); <-done })
	return ev
}

func (w *world) sessions(task uuid.UUID) []gen.Session {
	w.t.Helper()
	return get[gen.SessionList](w, "/sessions?limit=100&task_id="+task.String()).Items
}

func (w *world) comments(task uuid.UUID) []gen.Comment {
	w.t.Helper()
	return get[gen.CommentList](w, "/tasks/"+task.String()+"/comments").Items
}

func kinds(list []gen.Comment) map[string]bool {
	out := map[string]bool{}
	for _, c := range list {
		out[string(c.Kind)] = true
	}
	return out
}

func (w *world) respond(task gen.Task, body map[string]any) {
	w.t.Helper()
	if task.PendingRequest == nil {
		w.t.Fatalf("the task waits on no request: %+v", task)
	}
	body["request_id"] = task.PendingRequest.Id
	post[gen.Task](w, "/tasks/"+task.Id.String()+"/respond", body, http.StatusOK)
}

var sessionArg = regexp.MustCompile(`--session (\S+)`)

// recording reads the recording of a run through the API and through the
// terminal websocket and checks they agree.
func (w *world) recording(run uuid.UUID) string {
	w.t.Helper()
	status, data := w.do(http.MethodGet, "/runs/"+run.String()+"/recording", nil)
	if status != http.StatusOK {
		w.t.Fatalf("recording = %d: %s", status, data)
	}
	ws, resp, err := websocket.Dial(w.t.Context(), "ws://"+w.addr+"/v1/runs/"+run.String()+"/terminal", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {"__Host-session=test"}, "Origin": {origin}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		w.t.Fatalf("open the terminal: %v", err)
	}
	defer func() { _ = ws.CloseNow() }()
	var streamed []byte
	for {
		ctx, cancel := context.WithTimeout(w.t.Context(), 20*time.Second)
		typ, frame, err := ws.Read(ctx)
		cancel()
		if err != nil {
			w.t.Fatalf("read the terminal: %v", err)
		}
		if typ == websocket.MessageText {
			if string(frame) != `{"type":"end"}` {
				w.t.Fatalf("text frame %q", frame)
			}
			break
		}
		streamed = append(streamed, frame...)
	}
	if string(streamed) != string(data) {
		w.t.Errorf("the terminal and the recording differ: %d and %d bytes", len(streamed), len(data))
	}
	return string(data)
}

// The Research and the Plan step commit nothing, so nothing reaches the remote
// while the name of the branch can still change. The plan names the branch, and
// the Implement step pushes it under that name.
func TestThePlanNamesTheBranchAndImplementPushesIt(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	noQuestions := `{"outcome":"no_questions","comment":"Nothing to ask."}`
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: noQuestions}, agentEntry{Mode: "ok_no_commit", Result: namedPlanResult},
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	)

	task := w.newTask("Add cursor pagination")
	if task.Branch != fmt.Sprintf("windkraft/%d", task.Number) || task.BranchPushed {
		t.Fatalf("a new task has the branch %q, pushed %v", task.Branch, task.BranchPushed)
	}
	got := w.waitAt(task.Id, "plan_approval", "waiting_for_person")
	if got.Branch != "feat/some-change" || got.BranchPushed {
		t.Errorf("after the plan: branch %q, pushed %v", got.Branch, got.BranchPushed)
	}
	if branches := w.remoteBranches(); len(branches) != 0 {
		t.Errorf("Research and Plan pushed %v", branches)
	}
	w.respond(got, map[string]any{"outcome": "approve"})

	got = w.waitState(task.Id, "done")
	if got.Branch != "feat/some-change" || !got.BranchPushed {
		t.Errorf("at the end: branch %q, pushed %v", got.Branch, got.BranchPushed)
	}
	if brief := w.brief(3); !strings.Contains(brief, "Task branch: feat/some-change.") {
		t.Errorf("the brief of the implement run does not name the branch:\n%s", brief)
	}
	if branches := w.remoteBranches(); len(branches) != 1 || branches[0] != "feat/some-change" {
		t.Errorf("branches on the remote: %v", branches)
	}
	if w.branchOnRemote(got.Number) {
		t.Errorf("windkraft/%d is on the remote", got.Number)
	}
	h := got.Handover
	tip := strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "refs/heads/feat/some-change"))
	if h.PushedCommit == nil || *h.PushedCommit != tip {
		t.Errorf("pushed commit of the handover = %v, want %s", h.PushedCommit, tip)
	}
	if h.LastStep == nil || h.Usage == nil || h.Rules == nil {
		t.Errorf("handover = %+v", h)
	}
}

func TestDefaultWorkflowOfAPerson(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	ev := w.watchEvents()
	w.script(
		ok(questionsResult), ok(namedPlanResult),
		ok(result("implemented", "Built it.")), ok(`{"outcome":"changes_requested","comment":"Fix the cursor.","return_reason":"finding"}`),
		ok(result("implemented", "Fixed it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	)

	task := w.newTask("Add cursor pagination")
	if task.State != gen.TaskState("new") || task.CreatedBy != gen.TaskCreator("user") {
		t.Fatalf("created = %+v", task)
	}

	// The research step asks a question: the task waits for a person.
	got := w.waitAt(task.Id, "answers", "waiting_for_person")
	if got.PendingRequest == nil || got.PendingRequest.Kind != gen.Answers || got.PendingRequest.Questions == nil || len(*got.PendingRequest.Questions) != 1 {
		t.Fatalf("pending = %+v", got.PendingRequest)
	}
	if got.RunnerId == nil || *got.RunnerId != w.runner.Id {
		t.Errorf("the task is not bound to the runner: %+v", got.RunnerId)
	}
	inbox := get[gen.InboxList](w, "/inbox")
	if inbox.Total != 1 || inbox.Items[0].Reason != gen.InboxReasonHumanStep {
		t.Errorf("inbox = %+v", inbox)
	}
	if first := w.brief(1); !strings.Contains(first, "Add cursor pagination") || !strings.Contains(first, "Default branch: main. Task branch: windkraft/1.") {
		t.Errorf("the brief of the research run lacks the task:\n%s", first)
	}
	if want := "\nTask URL: http://app.test/app/tasks/" + task.Id.String() + "\n"; !strings.Contains(w.brief(1), want) {
		t.Errorf("the brief of the research run lacks %q:\n%s", want, w.brief(1))
	}

	// The recording of the first run is readable through the API and the terminal.
	sessions := w.sessions(task.Id)
	if len(sessions) != 1 || len(sessions[0].Runs) != 1 || sessions[0].Runs[0].State != gen.RunState("succeeded") {
		t.Fatalf("sessions = %+v", sessions)
	}
	if rec := w.recording(sessions[0].Runs[0].Id); !strings.Contains(rec, "agent start") || !strings.Contains(rec, "--resume=false") {
		t.Errorf("the recording does not show the agent: %q", rec)
	}

	// A person comments, then answers.
	post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "Use ids."}, http.StatusCreated)
	w.respond(got, map[string]any{"outcome": "answered", "comment": "Thanks.", "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}}})

	// The plan waits for the approval, and its text became the description.
	got = w.waitAt(task.Id, "plan_approval", "waiting_for_person")
	if got.Description != "## Plan\n\n1. Add the cursor." {
		t.Errorf("description = %q", got.Description)
	}
	if brief := w.brief(2); !strings.Contains(brief, "Paging") || !strings.Contains(brief, "cursor") || !strings.Contains(brief, "Use ids.") {
		t.Errorf("the brief of the plan lacks the question, the answer or the comment:\n%s", brief)
	}
	w.respond(got, map[string]any{"outcome": "approve"})

	// The rest runs without a person: implement, review with one round of
	// changes, implement again, review, security, the pull request, CI and merge.
	got = w.waitState(task.Id, "done")
	if got.PullRequestUrl == nil || *got.PullRequestUrl != pullRequest || got.CurrentRunId != nil || len(got.Actions) != 0 {
		t.Errorf("done = %+v", got)
	}
	if n := w.starts(); n != 8 {
		t.Fatalf("agent starts = %d, want 8", n)
	}

	// The second implement run resumed the session of the first.
	first, second := w.args(3), w.args(5)
	if !strings.Contains(first, "--resume=false") || !strings.Contains(second, "--resume=true") ||
		sessionArg.FindString(first) != sessionArg.FindString(second) || sessionArg.FindString(first) == "" {
		t.Errorf("implement runs: %q and %q", first, second)
	}
	if brief := w.brief(5); !strings.Contains(brief, "You continue your earlier session") || !strings.Contains(brief, "Fix the cursor.") {
		t.Errorf("the brief of the second implement run:\n%s", brief)
	}
	var implement gen.Session
	for _, s := range w.sessions(task.Id) {
		if s.StepKey == "implement" {
			implement = s
		}
	}
	if len(implement.Runs) != 2 || implement.Runs[0].Attempt != 1 || implement.Runs[1].Attempt != 2 {
		t.Errorf("implement session = %+v", implement)
	}

	// The runner read the changed lines of the merge, and the usage report has
	// them. The fake agent reports no tokens, so the runs get some here.
	if _, err := w.pool.Exec(t.Context(), "UPDATE runs SET usage_input_tokens = 150 WHERE ended_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	changes := get[gen.UsageReport](w, "/usage").MergedChanges
	if changes.Tasks != 1 || changes.LinesAdded != 12 || changes.LinesRemoved != 3 || changes.Tokens == 0 {
		t.Errorf("merged changes = %+v", changes)
	}

	// Comments of every kind a happy run makes.
	k := kinds(w.comments(task.Id))
	for _, want := range []string{"comment", "result", "response"} {
		if !k[want] {
			t.Errorf("no comment of kind %s: %v", want, k)
		}
	}

	// The branch of the task is on the remote, the checks ran through gh, and
	// the workspace is gone.
	// The plan named it.
	if got.Branch != "feat/some-change" || !slices.Contains(w.remoteBranches(), got.Branch) {
		t.Errorf("the branch %q is not on the remote", got.Branch)
	}
	calls := w.ghCalls()
	for _, want := range []string{`"pr","checks"`, `"pr","merge"`, "--squash"} {
		if !strings.Contains(calls, want) {
			t.Errorf("gh was not called with %q:\n%s", want, calls)
		}
	}
	w.eventually("the workspace is removed", func() bool { return !slices.Contains(w.run.ws.Tasks(), task.Id) })
	var live int
	if err := w.pool.QueryRow(t.Context(), "SELECT count(*) FROM sessions WHERE task_id = $1 AND NOT ended", task.Id).Scan(&live); err != nil || live != 0 {
		t.Errorf("live sessions = %d, %v", live, err)
	}

	// The stream carried the changes.
	w.eventually("the events of the walk", func() bool {
		return ev.has("task") && ev.has("run") && ev.has("session") && ev.has("comment") && ev.has("inbox")
	})
}

// A failed check runs again once: the task stays in CI, shows the check that
// runs again and goes on when it passes.
func TestCIRepeatsAFailedCheckBeforeTheTaskGoesBack(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	pr := func(state string) ghStep {
		b, _ := json.Marshal(map[string]string{"state": state, "headRefOid": sha, "body": "Why.", "title": "feat: x"})
		return ghStep{Stdout: string(b)}
	}
	list := func(bucket string) ghStep {
		return ghStep{Stdout: `[{"name":"build","bucket":"` + bucket + `","link":"https://github.com/example/shop/actions/runs/11/job/1"}]`}
	}
	runs := func(attempt int, conclusion string) ghStep {
		return ghStep{Stdout: fmt.Sprintf(`{"workflow_runs":[{"id":11,"run_attempt":%d,"status":"completed","conclusion":%q}]}`, attempt, conclusion)}
	}
	script := ghScript(pr("OPEN"))
	script.Checks = []ghStep{list("fail"), list("pending")}
	script.Runs = []ghStep{runs(1, "failure")}
	script.Rerun = []ghStep{{}}
	testutil.WriteGHScript(t, w.ghDir, script)
	w.script(
		ok(result("no_questions", "Nothing to ask.")), ok(namedPlanResult),
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	)

	task := w.newTask("Add cursor pagination")
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	w.eventually("the task shows the repeated check", func() bool {
		got := w.task(task.Id)
		return stepOf(got) == "ci" && got.RepeatingChecks != nil && slices.Equal(*got.RepeatingChecks, []string{"build"})
	})

	script.View = []ghStep{pr("OPEN"), pr("MERGED")}
	script.Checks = []ghStep{list("pass")}
	script.Runs = []ghStep{runs(2, "success")}
	testutil.WriteGHScript(t, w.ghDir, script)

	got := w.waitState(task.Id, "done")
	if got.RepeatingChecks != nil {
		t.Errorf("a finished task repeats %q", *got.RepeatingChecks)
	}
	if n := w.starts(); n != 6 {
		t.Errorf("agent starts = %d, want 6: the repeat starts no agent", n)
	}
	if !slices.ContainsFunc(w.comments(task.Id), func(c gen.Comment) bool {
		return strings.Contains(c.Body, "Failed first and passed on the repeat: build.")
	}) {
		t.Errorf("no comment names the repeated check: %+v", w.comments(task.Id))
	}
	if n := strings.Count(w.ghCalls(), "rerun-failed-jobs"); n != 1 {
		t.Errorf("%d repeats", n)
	}
}

func TestATaskOfAnAgentGoesThroughTriage(t *testing.T) {
	w := newWorld(t, 2)
	w.script(
		// The parent asks a question and names more work.
		ok(`{"outcome":"questions","comment":"Asking.","questions":[{"id":"q1","title":"Paging","body":"Which?"}],
			"new_tasks":[{"title":"Follow up","description":"More work.","priority":"high"}]}`),
		// The triage run of the new task tries to create work: that is ignored.
		ok(`{"outcome":"judged","comment":"A real need.","new_tasks":[{"title":"ignored"}]}`),
		ok(questionsResult),
	)
	parent := w.newTask("Parent")
	w.waitAt(parent.Id, "answers", "waiting_for_person")

	// The new task was made by an agent and enters the triage step.
	var child gen.TaskSummary
	w.eventually("the new task of the agent", func() bool {
		for _, it := range get[gen.TaskList](w, "/tasks").Items {
			if it.Title == "Follow up" {
				child = it
			}
		}
		return child.Id != uuid.Nil
	})
	if child.CreatedBy != gen.TaskCreator("agent") || child.Priority != gen.PriorityHigh {
		t.Errorf("child = %+v", child)
	}
	got := w.waitAt(child.Id, "triage_approval", "waiting_for_person")
	if got.ParentTaskId == nil || *got.ParentTaskId != parent.Id || got.Description != "More work." {
		t.Errorf("child = %+v", got)
	}
	if n := len(get[gen.TaskList](w, "/tasks").Items); n != 2 {
		t.Errorf("the triage step created work: %d tasks", n)
	}
	notes := w.comments(parent.Id)
	var created bool
	for _, c := range notes {
		created = created || (c.Code != nil && *c.Code == "task_created")
	}
	if !created {
		t.Errorf("the parent has no note of the new task: %+v", notes)
	}

	// The approval lets the task go on to research.
	w.respond(got, map[string]any{"outcome": "approve"})
	w.waitAt(child.Id, "answers", "waiting_for_person")
	post[gen.Task](w, "/tasks/"+child.Id.String()+"/cancel", nil, http.StatusOK)
	w.waitState(child.Id, "canceled")
}

func TestTriageClosesADuplicateAndAPersonReopensIt(t *testing.T) {
	w := newWorld(t, 2)
	w.script(
		ok(`{"outcome":"questions","comment":"Asking.","questions":[{"id":"q1","title":"Paging","body":"Which?"}],
			"new_tasks":[{"title":"Page the list"}]}`),
		// A triage changes nothing, so its branch is not pushed.
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"duplicate","comment":"Known.","duplicate_of":{"task_number":1,"facts":"Also the order list."}}`},
	)
	parent := w.newTask("Add cursor pagination")
	if parent.Number != 1 {
		t.Fatalf("the first task is #%d", parent.Number)
	}
	var child gen.TaskSummary
	w.eventually("the duplicate closes", func() bool {
		for _, it := range get[gen.TaskList](w, "/tasks").Items {
			if it.Title == "Page the list" {
				child = it
			}
		}
		return child.State == "canceled"
	})
	got := get[gen.Task](w, "/tasks/"+child.Id.String())
	if got.DuplicateOf == nil || got.DuplicateOf.Id != parent.Id {
		t.Fatalf("duplicate_of = %+v", got.DuplicateOf)
	}
	original := get[gen.Task](w, "/tasks/"+parent.Id.String())
	if original.ReportCount != 2 || len(original.Reports) != 1 || original.Reports[0].Task.Id != child.Id {
		t.Errorf("original = %d, %+v", original.ReportCount, original.Reports)
	}

	post[gen.Task](w, "/tasks/"+child.Id.String()+"/reopen", nil, http.StatusOK)
	w.waitAt(child.Id, "triage_approval", "waiting_for_person")
	if n := get[gen.Task](w, "/tasks/"+parent.Id.String()).ReportCount; n != 1 {
		t.Errorf("count after reopen = %d", n)
	}
}

func TestBlockedNeedsAttentionAndRetryResumes(t *testing.T) {
	w := newWorld(t, 1)
	w.script(ok(`{"outcome":"blocked","comment":"The repository is empty.","description":"ignored"}`), ok(questionsResult))
	task := w.newTask("Blocked")
	got := w.waitState(task.Id, "needs_attention")
	if got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("agent_blocked") || got.AttentionDetail == nil || *got.AttentionDetail != "The repository is empty." || got.Description == "ignored" {
		t.Fatalf("task = %+v", got)
	}
	inbox := get[gen.InboxList](w, "/inbox")
	if inbox.Total != 1 || inbox.Items[0].Reason != gen.InboxReasonNeedsAttention {
		t.Errorf("inbox = %+v", inbox)
	}
	post[gen.Task](w, "/tasks/"+task.Id.String()+"/retry", nil, http.StatusOK)
	w.waitAt(task.Id, "answers", "waiting_for_person")
	if !strings.Contains(w.args(2), "--resume=true") {
		t.Errorf("the retry did not resume the session: %s", w.args(2))
	}
}

func TestStopThroughTheAPI(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "hang"})
	task := w.newTask("Stop me")
	var run uuid.UUID
	w.eventually("a running run", func() bool {
		got := w.task(task.Id)
		if got.CurrentRunId != nil && statusOf(got) == "running" {
			run = *got.CurrentRunId
		}
		return run != uuid.Nil
	})
	if n := get[gen.Scheduler](w, "/scheduler").RunningTasks; n != 1 {
		t.Errorf("running tasks while the run is alive = %d, want 1", n)
	}
	// The first output of the agent has arrived.
	w.eventually("output of the run", func() bool {
		for _, s := range w.sessions(task.Id) {
			for _, r := range s.Runs {
				if r.Id == run && r.RecordingSize > 0 {
					return true
				}
			}
		}
		return false
	})

	post[gen.Run](w, "/runs/"+run.String()+"/stop", nil, http.StatusOK)
	got := w.waitState(task.Id, "needs_attention")
	if got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("stopped") {
		t.Fatalf("task = %+v", got)
	}
	if n := get[gen.Scheduler](w, "/scheduler").RunningTasks; n != 0 {
		t.Errorf("running tasks after the run ended = %d, want 0", n)
	}
	var state string
	if err := w.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", run).Scan(&state); err != nil || state != "stopped" {
		t.Errorf("run state = %q, %v", state, err)
	}
	if rec := w.recording(run); !strings.Contains(rec, "mode=hang") && !strings.Contains(rec, "agent start") {
		t.Errorf("recording = %q", rec)
	}
	// A run that ended cannot be stopped again.
	if status, _ := w.do(http.MethodPost, "/runs/"+run.String()+"/stop", nil); status != http.StatusConflict {
		t.Errorf("a second stop = %d, want 409", status)
	}
}

// A task is parked before its branch has a commit, and main moves on. The next
// run starts from the new main.
func TestAParkedTaskStartsAgainFromTheCurrentDefaultBranch(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "hang"})
	task := w.newTask("Park me")
	w.eventually("the agent has started", func() bool { return w.starts() == 1 })
	post[gen.Task](w, "/tasks/"+task.Id.String()+"/defer", nil, http.StatusOK)
	w.waitState(task.Id, "backlog")

	other := filepath.Join(t.TempDir(), "other")
	testutil.Git(t, ".", "clone", "--quiet", w.bare, other)
	testutil.Git(t, other, "commit", "--quiet", "--allow-empty", "-m", "chore: move main")
	testutil.Git(t, other, "push", "--quiet", "origin", "HEAD:main")
	main := testutil.Git(t, other, "rev-parse", "HEAD")

	w.script(agentEntry{Mode: "ok_no_commit", Result: questionsResult})
	post[gen.Task](w, "/tasks/"+task.Id.String()+"/activate", nil, http.StatusOK)
	w.waitAt(task.Id, "answers", "waiting_for_person")

	worktree, err := w.run.ws.WorktreeDir(task.Id)
	if err != nil {
		t.Fatal(err)
	}
	if head := testutil.Git(t, worktree, "rev-parse", "HEAD"); head != main {
		t.Errorf("the worktree stands on %s, want the new main %s", head, main)
	}
	if branches := w.remoteBranches(); len(branches) != 0 {
		t.Errorf("branches on the remote: %q", branches)
	}
}

func TestARunnerRestartInTheMiddleOfARunKeepsTheResult(t *testing.T) {
	w := newWorld(t, 1)
	// The agent writes its result and then idles. The runner is told to wait for
	// an hour before it ends the agent, so the result is only on disk.
	w.stopRunner()
	w.settle = time.Hour
	w.startRunner(w.token)
	w.waitConnected(true)
	w.script(agentEntry{Mode: "result_hang", Result: questionsResult, NoCommit: true})

	task := w.newTask("Restart the runner")
	var run uuid.UUID
	w.eventually("a running run", func() bool {
		got := w.task(task.Id)
		if got.CurrentRunId != nil && statusOf(got) == "running" {
			run = *got.CurrentRunId
		}
		return run != uuid.Nil
	})
	runDir, err := w.run.ws.RunDir(task.Id, run)
	if err != nil {
		t.Fatal(err)
	}
	w.eventually("the result file", func() bool {
		st, err := os.Stat(filepath.Join(runDir, workspace.OutDir, workspace.ResultFile))
		return err == nil && st.Size() > 0
	})

	// The runner restarts: the run ends with the result it found.
	w.stopRunner()
	w.settle = 300 * time.Millisecond
	w.startRunner(w.token)
	w.waitConnected(true)
	got := w.waitAt(task.Id, "answers", "waiting_for_person")
	// The research step may not push, so its branch stays off the remote.
	if w.branchOnRemote(got.Number) {
		t.Errorf("the branch windkraft/%d is on the remote after a step that may not push", got.Number)
	}
	var state string
	if err := w.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", run).Scan(&state); err != nil || state != "succeeded" {
		t.Errorf("run state = %q, %v", state, err)
	}
}

func TestATaskContinuesByItselfAfterItsRunnerRestarted(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "hang"}, agentEntry{Mode: "gate_ok", Result: questionsResult, NoCommit: true})
	task := w.newTask("Restart during a run")
	var first uuid.UUID
	w.eventually("a running run", func() bool {
		got := w.task(task.Id)
		if got.CurrentRunId != nil && statusOf(got) == "running" {
			first = *got.CurrentRunId
		}
		return first != uuid.Nil
	})
	w.eventually("the agent", func() bool {
		var state string
		err := w.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", first).Scan(&state)
		return err == nil && state == "running"
	})
	// The state is set before the agent takes its entry. Stopped in between, the repeated run would hang too.
	w.eventually("the agent has taken its entry", func() bool { return w.starts() == 1 })

	w.stopRunner()
	w.startRunner(w.token)
	w.waitConnected(true)
	w.eventually("the repeated run", func() bool {
		got := w.task(task.Id)
		return statusOf(got) == "running" && got.CurrentRunId != nil && *got.CurrentRunId != first
	})
	var failures, interruptions int
	count := "SELECT coalesce(sum(failures), 0), coalesce(sum(interruptions), 0) FROM task_step_counters WHERE task_id = $1"
	if err := w.pool.QueryRow(t.Context(), count, task.Id).Scan(&failures, &interruptions); err != nil || failures != 0 || interruptions != 1 {
		t.Errorf("failures = %d, interruptions = %d, %v, want 0 and 1", failures, interruptions, err)
	}
	if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.waitAt(task.Id, "answers", "waiting_for_person")
}

func TestAServerRestartInTheMiddleOfARunIsRecoveredFromTheDatabase(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "gate_ok", Result: questionsResult, NoCommit: true}, ok(questionsResult))
	running := w.newTask("Running")
	var run uuid.UUID
	w.eventually("a running run", func() bool {
		got := w.task(running.Id)
		if got.CurrentRunId != nil && statusOf(got) == "running" {
			run = *got.CurrentRunId
		}
		return run != uuid.Nil
	})
	waiting := w.newTask("Waiting")
	w.waitAt(waiting.Id, "research", "waiting")

	// The server stops and starts again on the same address.
	w.stopServer()
	w.startServer(w.addr)
	w.waitConnected(true)
	if got := w.task(running.Id); statusOf(got) != "running" || got.CurrentRunId == nil || *got.CurrentRunId != run {
		t.Fatalf("the run was lost by the restart: %+v", got)
	}
	if got := w.task(waiting.Id); statusOf(got) != "waiting" {
		t.Fatalf("the waiting task = %+v", got)
	}

	// The gate opens: the run ends, and the new scheduler places the waiting task.
	if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.waitAt(running.Id, "answers", "waiting_for_person")
	w.waitAt(waiting.Id, "answers", "waiting_for_person")
	var state string
	if err := w.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", run).Scan(&state); err != nil || state != "succeeded" {
		t.Errorf("run state = %q, %v", state, err)
	}
}

func TestFreshQuotaEndsOnlyTheCurrentLimitPause(t *testing.T) {
	// The runner checks for quiet output on a real ticker. Keep both clock
	// advances behind it and use whole seconds for the database round trip.
	start := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Second)
	w := newWorldWithClock(t, 1, gen.Claude, &clock{t: start})
	ctx := t.Context()
	reset := start.Add(3 * time.Hour)
	limit := agentEntry{Mode: "usage", Output: fmt.Sprintf("Claude usage limit reached|%d", reset.Unix())}
	// Another runner can read the same account without read access.
	reader := post[gen.RunnerWithToken](w, "/runners", map[string]any{
		"name": "reader", "enabled": true, "read_access": false,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": 1}},
	}, http.StatusCreated)
	ws, resp, err := websocket.Dial(ctx, "ws://"+w.addr+"/v1/runner/connect", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + reader.Token}}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	send := func(v any) {
		t.Helper()
		raw, err := wire.Marshal(v)
		if err == nil {
			err = ws.Write(ctx, websocket.MessageText, raw)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	send(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: w.version})
	if _, _, err := ws.Read(ctx); err != nil {
		t.Fatal(err)
	}
	beat := func(week int, limits ...wire.Limit) {
		t.Helper()
		now := w.clock.Now()
		limits = append(limits, wire.Limit{Window: "week", LeftPercent: &week, ObservedAt: &now})
		send(wire.Heartbeat{Type: wire.TypeHeartbeat, Limits: map[string][]wire.Limit{"claude": limits}})
		w.eventually("weekly heartbeat marker", func() bool {
			var got int
			return w.pool.QueryRow(ctx, `SELECT left_percent FROM provider_account_limits WHERE "window"='week'`).Scan(&got) == nil && got == week
		})
	}
	left, at := 100, w.clock.Now()
	sample := wire.Limit{Window: "five_hour", LeftPercent: &left, ObservedAt: &at, ResetsAt: &reset}
	beat(98, sample)
	w.script(limit, limit, ok(questionsResult))
	task := w.newTask("Early reset")
	paused := func() bool {
		s := get[gen.Scheduler](w, "/scheduler")
		for _, a := range get[gen.ProviderAccountList](w, "/provider-accounts").Items {
			if a.Name == "personal" {
				return len(s.LimitPauses) == 1 && a.PausedUntil != nil && a.PausedUntil.Equal(reset)
			}
		}
		return false
	}
	w.eventually("first pause", paused)
	w.clock.Advance(time.Second)
	beat(97)
	beat(96, sample)
	if !paused() {
		t.Fatal("weekly or cached reading released the account")
	}
	fresh := w.clock.Now()
	sample.ObservedAt = &fresh
	beat(95, sample)
	w.eventually("second limit before the deadline", func() bool { return w.starts() == 2 && paused() })
	beat(94, sample)
	// Require a scheduler pass after the replay.
	w.exec(`UPDATE task_stays SET reason='' WHERE task_id=$1 AND ended_at IS NULL`, task.Id)
	waitReason := func(want string) {
		t.Helper()
		w.eventually("scheduler records "+want, func() bool {
			var reason string
			return w.pool.QueryRow(ctx, "SELECT reason FROM task_stays WHERE task_id=$1 AND ended_at IS NULL", task.Id).Scan(&reason) == nil && reason == want
		})
	}
	waitReason("limit_pause")
	if !paused() || w.starts() != 2 || !w.clock.Now().Before(reset) {
		t.Fatal("replay did not preserve the second pause")
	}
	// A genuine recovery still has to clear the reserve.
	w.exec("UPDATE provider_accounts SET reserve_percent=20 WHERE name='personal'")
	w.clock.Advance(time.Second)
	low := w.clock.Now()
	sample.ObservedAt = &low
	left = 10
	beat(93, sample)
	waitReason("below_reserve")
	if len(get[gen.Scheduler](w, "/scheduler").LimitPauses) != 0 || w.starts() != 2 {
		t.Fatal("reserve did not hold after recovery")
	}
}

func TestAUsageLimitPausesTheAccountUntilTheClockPassesIt(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "usage"}, ok(questionsResult))
	task := w.newTask("Limited")

	w.eventually("the usage limit note", func() bool {
		for _, c := range w.comments(task.Id) {
			if c.Code != nil && *c.Code == "usage_limit" {
				return true
			}
		}
		return false
	})
	if got := w.task(task.Id); got.State != gen.TaskState("active") || statusOf(got) != "waiting" {
		t.Fatalf("task = %+v", got)
	}
	k := kinds(w.comments(task.Id))
	if !k["system"] {
		t.Errorf("no system comment: %v", k)
	}
	scheduler := get[gen.Scheduler](w, "/scheduler")
	if len(scheduler.LimitPauses) != 1 || scheduler.LimitPauses[0].Account != "personal" || !scheduler.LimitPauses[0].PausedUntil.After(w.clock.Now()) {
		t.Fatalf("pauses = %+v", scheduler.LimitPauses)
	}

	// No run starts during the pause, however long the scheduler looks.
	time.Sleep(600 * time.Millisecond)
	if n := w.starts(); n != 1 {
		t.Fatalf("a run started during the pause: %d starts", n)
	}
	w.clock.Advance(26 * time.Hour)
	w.waitAt(task.Id, "answers", "waiting_for_person")
	if n := w.starts(); n != 2 {
		t.Errorf("starts = %d", n)
	}
	var failures int
	if err := w.pool.QueryRow(t.Context(), "SELECT COALESCE(sum(failures), 0) FROM task_step_counters WHERE task_id = $1", task.Id).Scan(&failures); err != nil || failures != 0 {
		t.Errorf("a usage limit counted as a failure: %d, %v", failures, err)
	}
}

func TestRotatingTheTokenDropsTheConnection(t *testing.T) {
	w := newWorld(t, 1)
	rotated := post[gen.RunnerWithToken](w, "/runners/"+w.runner.Id.String()+"/rotate-token", nil, http.StatusOK)
	// The live connection ends and the old token is refused.
	w.waitConnected(false)
	w.stopRunner()
	w.startRunner(rotated.Token)
	w.waitConnected(true)
}

// A person leaves each kind of question to the agent: one by the flag, the rest
// by decide_all_open. The next brief shows the answer, and the level of the
// project reaches the task, its brief and the task an agent creates.
func TestAnswersLeftToTheAgent(t *testing.T) {
	w := newWorld(t, 1)
	if status, data := w.do(http.MethodPatch, "/projects/"+w.project.Id.String(), map[string]any{"default_ask_level": "owner_decisions"}); status != http.StatusOK {
		t.Fatalf("patch the project = %d: %s", status, data)
	}
	const questions = `{"outcome":"questions","comment":"Three questions.","questions":[` +
		`{"id":"q1","title":"Limit","body":"How many?","recommended":"50"},` +
		`{"id":"q2","title":"Paging","body":"Which kind?","kind":"single","options":[{"label":"Cursor"},{"label":"Offset"}],"recommended_options":["Cursor"],"recommended":"Stable."},` +
		`{"id":"q3","title":"Formats","body":"Which?","kind":"multiple","options":[{"label":"JSON"},{"label":"CSV"}]}]}`
	// The plan creates a task. Its triage run is the third start.
	const plan = `{"outcome":"planned","comment":"Plan ready.","description":"## Plan\n\n1. Add the cursor.","branch":"feat/some-change","new_tasks":[{"title":"Follow up"}]}`
	w.script(ok(questions), ok(plan), ok(`{"outcome":"judged","comment":"A real need."}`))

	task := w.newTask("Add cursor pagination")
	if task.AskLevel != gen.OwnerDecisions {
		t.Fatalf("the task took the level %q", task.AskLevel)
	}
	got := w.waitAt(task.Id, "answers", "waiting_for_person")
	if got.PendingRequest == nil || got.PendingRequest.Questions == nil || len(*got.PendingRequest.Questions) != 3 {
		t.Fatalf("pending = %+v", got.PendingRequest)
	}
	if first := w.brief(1); !strings.Contains(first, "# How much you ask") {
		t.Errorf("the brief of the research run lacks the ask block:\n%s", first)
	}
	w.respond(got, map[string]any{
		"outcome": "answered", "decide_all_open": true,
		"answers": []map[string]any{{"question_id": "q1", "decide_yourself": true}},
	})
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")

	// The task an agent creates takes the default of the project.
	var child gen.AskLevel
	if err := w.pool.QueryRow(t.Context(), "SELECT ask_level FROM tasks WHERE parent_task_id = $1", task.Id).Scan(&child); err != nil || child != gen.OwnerDecisions {
		t.Errorf("the task of the agent has the level %q, %v", child, err)
	}

	brief := w.brief(2)
	if n := strings.Count(brief, "Answer: The person left this decision to you."); n != 3 {
		t.Errorf("the brief of the plan shows %d answers left to the agent, want 3:\n%s", n, brief)
	}
	for _, want := range []string{"Recommendation: 50", "Recommendation: Cursor (Stable.)", "# How much you ask"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief of the plan lacks %q:\n%s", want, brief)
		}
	}
}

// A host with one Codex account and nothing chosen: the steps take that account.
func TestAStepWithoutAChoiceRunsOnTheOnlyCodexAccount(t *testing.T) {
	caller := t.TempDir()
	t.Setenv("HOME", caller)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CODEX_API_KEY", "")
	w := newWorldOf(t, 1, gen.Codex)
	w.script(ok(questionsResult))
	task := w.newTask("Add cursor pagination")
	w.waitAt(task.Id, "answers", "waiting_for_person")
	sessions := w.sessions(task.Id)
	if len(sessions) != 1 || sessions[0].AgentType != gen.Codex || sessions[0].Account != "personal" || sessions[0].Model != "" {
		t.Fatalf("sessions = %+v, want one on codex and the account personal with the default model", sessions)
	}
	if _, err := os.Stat(filepath.Join(caller, ".codex")); !os.IsNotExist(err) {
		t.Errorf("expected no Codex home in the caller's directory, stat error = %v", err)
	}
	got := sessions[0].Runs[0].Plugins
	if got == nil || len(*got) != 1 || (*got)[0].Id != "conventions@example" || (*got)[0].Version != "1.2.3" {
		t.Fatalf("persisted Codex inventory %v", got)
	}
}

// A default of "any account of codex" with a model: the run carries the model.
func TestADefaultOfAnyCodexAccountSetsTheModelOfTheRun(t *testing.T) {
	w := newWorldOf(t, 1, gen.Codex)
	status, data := w.do(http.MethodPut, "/settings", map[string]any{
		"suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil}, "independent_family": false,
		"default_run": map[string]any{"provider": "codex", "model": "gpt-5.5"},
	})
	if status != http.StatusOK {
		t.Fatalf("PUT /settings = %d: %s", status, data)
	}
	w.script(ok(questionsResult))
	task := w.newTask("Add cursor pagination")
	w.waitAt(task.Id, "answers", "waiting_for_person")
	sessions := w.sessions(task.Id)
	if len(sessions) != 1 || sessions[0].AgentType != gen.Codex || sessions[0].Account != "personal" || sessions[0].Model != "gpt-5.5" {
		t.Fatalf("sessions = %+v, want codex, personal and gpt-5.5", sessions)
	}
	if args := w.args(1); !strings.Contains(args, "gpt-5.5") {
		t.Errorf("the program started with %q, want the model", args)
	}
}

// A workflow with one agent step that reads the code and reports: no queue, no
// check and no pull request. Its report is a comment and nothing is pushed.
func TestAWorkflowThatReadsAndReportsRunsToDone(t *testing.T) {
	w := newWorldOf(t, 1, gen.Codex)
	wf := post[gen.Workflow](w, "/workflows", map[string]any{"name": "report", "steps": []any{map[string]any{
		"key": "report", "name": "Report", "type": "agent",
		"agent":    map[string]any{"instruction": "Read the code and report what you find. Change nothing."},
		"outcomes": []any{map[string]any{"key": "reported", "to": "done"}},
	}}}, http.StatusCreated)
	if status, data := w.do(http.MethodPatch, "/projects/"+w.project.Id.String(), map[string]any{"workflow_id": wf.Id}); status != http.StatusOK {
		t.Fatalf("PATCH the project = %d: %s", status, data)
	}
	w.script(agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"reported","comment":"The code pages with offsets."}`})

	task := w.newTask("How does the list page?")
	got := w.waitState(task.Id, "done")
	if got.PullRequestUrl != nil || got.BranchPushed || got.WorkflowId != wf.Id || got.WorkflowRevision != 1 {
		t.Errorf("task = %+v", got)
	}
	if branches := w.remoteBranches(); len(branches) != 0 {
		t.Errorf("pushed %v", branches)
	}
	if !slices.ContainsFunc(w.comments(task.Id), func(c gen.Comment) bool { return strings.Contains(c.Body, "The code pages with offsets.") }) {
		t.Errorf("comments = %+v", w.comments(task.Id))
	}
}

// The brief lists the other open tasks of the project and the tasks that
// merged lately, and nothing of another project or of tasks that wait or ended.
func TestBriefListsTheOtherTasksOfTheProject(t *testing.T) {
	w := newWorld(t, 1)
	other := post[gen.Project](w, "/projects", map[string]any{"name": "other", "repository_url": "https://github.com/example/other", "workflow_id": w.project.WorkflowId}, http.StatusCreated)
	insert := func(project uuid.UUID, title, state, step, status, pr string, ago time.Duration) {
		t.Helper()
		var stepKey, stepStatus, reason, url *string
		if step != "" {
			stepKey = &step
		}
		if status != "" {
			stepStatus = &status
		}
		if state == "needs_attention" {
			r := "run_failed"
			reason = &r
		}
		if pr != "" {
			url = &pr
		}
		w.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_reason, pull_request_url, created_by, created_by_user_id, state_changed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'user', $8, now() - $9::interval)`,
			project, title, state, stepKey, stepStatus, reason, url, w.user.ID, fmt.Sprintf("%d seconds", int(ago.Seconds())))
	}
	insert(w.project.Id, "Running neighbor", "active", "implement", "running", "", time.Minute)
	insert(w.project.Id, "Waiting neighbor", "active", "plan_approval", "waiting_for_person", pullRequest, 2*time.Minute)
	insert(w.project.Id, "Broken neighbor", "needs_attention", "review", "", "", 3*time.Minute)
	insert(w.project.Id, "Old step neighbor", "needs_attention", "gone_step", "", "", 4*time.Minute)
	insert(w.project.Id, "Backlog task", "backlog", "", "", "", time.Minute)
	insert(w.project.Id, "Canceled task", "canceled", "", "", "", time.Minute)
	insert(w.project.Id, "Merged old", "done", "", "", "", 2*time.Hour)
	insert(w.project.Id, "Merged new", "done", "", "", pullRequest, time.Hour)
	insert(other.Id, "Task of the other project", "active", "implement", "running", "", time.Minute)
	insert(other.Id, "Merged elsewhere", "done", "", "", "", time.Minute)

	w.exec("UPDATE tasks SET branch = 'feat/neighbor' WHERE title = 'Running neighbor'")
	w.script(ok(result("no_questions", "Nothing open.")))
	w.newTask("Add cursor pagination")
	w.eventually("the research run starts", func() bool { return w.starts() >= 1 })
	got := w.brief(1)
	for _, want := range []string{
		"Running neighbor | step Implement, running | branch feat/neighbor\n",
		"Waiting neighbor | step Plan approval, waiting for a person | branch windkraft/",
		"| pull request " + pullRequest + "\n",
		"Broken neighbor | step Review, needs attention |",
		"Old step neighbor | step gone_step, needs attention |",
		"# Recently merged into main",
		"Merged new, done ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the brief lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"Add cursor pagination | step", "Backlog task", "Canceled task", "Task of the other project", "Merged elsewhere", "more left out"} {
		if strings.Contains(got, not) {
			t.Errorf("the brief has %q:\n%s", not, got)
		}
	}
	if strings.Index(got, "Merged new") > strings.Index(got, "Merged old") {
		t.Errorf("the merged tasks are not newest first:\n%s", got)
	}
}

// With more open tasks than fit, the brief lists the newest and counts the rest.
func TestBriefCountsTheOtherTasksLeftOut(t *testing.T) {
	w := newWorld(t, 1)
	for i := range 13 {
		w.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by, created_by_user_id, state_changed_at)
			VALUES ($1, $2, 'active', 'implement', 'running', 'user', $3, now() - $4::interval)`,
			w.project.Id, fmt.Sprintf("Neighbor %02d", i), w.user.ID, fmt.Sprintf("%d minutes", i+1))
	}
	w.script(ok(result("no_questions", "Nothing open.")))
	w.newTask("Add cursor pagination")
	w.eventually("the research run starts", func() bool { return w.starts() >= 1 })
	got := w.brief(1)
	if n := strings.Count(got, "| branch windkraft/"); n != 10 {
		t.Errorf("the brief lists %d tasks:\n%s", n, got)
	}
	if !strings.Contains(got, "Neighbor 09") || strings.Contains(got, "Neighbor 10") {
		t.Errorf("the brief does not list exactly the newest ten:\n%s", got)
	}
	if !strings.Contains(got, "(3 more left out.)") || !strings.Contains(got, "Check overlap before edits") {
		t.Errorf("the brief lacks the count of the rest:\n%s", got)
	}
}

// The brief of a step that may create work says to look for similar tasks first,
// with the ID of the project of the task.
func TestBriefAsksToLookForSimilarTasksBeforeFiling(t *testing.T) {
	w := newWorld(t, 1)
	w.script(ok(result("no_questions", "Nothing open.")))
	w.newTask("Add cursor pagination")
	w.eventually("the research run starts", func() bool { return w.starts() >= 1 })
	got := w.brief(1)
	for _, want := range []string{"/v1/tasks/similar", `--data-urlencode "project_id=` + w.project.Id.String() + `"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the brief lacks %q:\n%s", want, got)
		}
	}
}

func TestCodexRejectedLoginWaits(t *testing.T) {
	w := newWorldOf(t, 1, gen.Codex)
	w.stopRunner()
	dir := filepath.Join(w.runnerHome, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\n[ \"$1\" = exec ] || exit 0\nif mkdir \"$CODEX_HOME/sessions/first\" 2>/dev/null; then echo 'ordinary failure' >&2; exit 1; fi\nif grep -q repaired \"$CODEX_HOME/auth.json\"; then\n echo '" + questionsResult + "' > \"$WINDKRAFT_RESULT_FILE\"\n exit 0\nfi\necho 'Error: Not logged in. Run `codex login` or set CODEX_API_KEY.' >&2\nexit 1\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil { //nolint:gosec // executable test program
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	put := func(value string) {
		t.Helper()
		if err := root.WriteFile("auth.json", []byte(`{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"`+value+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("initial")
	w.startWithAdapter(w.token, agent.Codex{Binary: program})
	w.waitConnected(true)
	task := w.newTask("Wait for sign-in")
	waitForRejection := func(runs int) {
		t.Helper()
		w.eventually("refused start", func() bool {
			var count int
			return w.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs r JOIN sessions s ON s.id=r.session_id WHERE s.task_id=$1", task.Id).Scan(&count) == nil && count == runs
		})
		w.eventually("signed out", func() bool {
			var out bool
			return w.pool.QueryRow(t.Context(), "SELECT sign_in_state='signed_out' AND sign_in_reason='not_signed_in' FROM runner_capacities WHERE runner_id=$1", w.runner.Id).Scan(&out) == nil && out
		})
		w.waitAt(task.Id, "research", "waiting")
		var failures, visits int
		if err := w.pool.QueryRow(t.Context(), "SELECT failures,visits FROM task_step_counters WHERE task_id=$1 AND step_key='research'", task.Id).Scan(&failures, &visits); err != nil || failures != 1 || visits != 1 {
			t.Errorf("failures = %d, visits = %d, %v", failures, visits, err)
		}
	}
	waitForRejection(2)
	var rejected uuid.UUID
	if err := w.pool.QueryRow(t.Context(), "SELECT r.id FROM runs r JOIN sessions s ON s.id=r.session_id WHERE s.task_id=$1 ORDER BY r.id DESC LIMIT 1", task.Id).Scan(&rejected); err != nil {
		t.Fatal(err)
	}
	if pauses := get[gen.Scheduler](w, "/scheduler").LimitPauses; len(pauses) != 0 {
		t.Error("a rejection paused the account")
	}
	w.stopServer()
	w.startServer(w.addr)
	w.waitConnected(true)
	check := func() {
		t.Helper()
		w.eventually("runner accepts a sign-in check", func() bool { return w.srv.app.Hub.RequestSignInCheck(w.runner.Id) == nil })
		w.eventually("answer to the check", func() bool { return !w.srv.app.Hub.SignInChecking(w.runner.Id) })
	}
	check()
	if statusOf(w.task(task.Id)) != "waiting" {
		t.Error("an unchanged login resumed the step")
	}
	w.stopRunner()
	w.waitConnected(false)
	w.startWithAdapter(w.token, agent.Codex{Binary: program})
	w.waitConnected(true)
	check()
	waitForRejection(3)
	put("repaired")
	check()
	w.waitAt(task.Id, "answers", "waiting_for_person")
	if err := w.srv.app.Engine.Reports().RunFinished(t.Context(), rejected, engine.RunFinished{SignedOut: true}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := w.pool.QueryRow(t.Context(), "SELECT sign_in_state FROM runner_capacities WHERE runner_id=$1", w.runner.Id).Scan(&state); err != nil || state != "signed_in" {
		t.Errorf("login after duplicate finish = %q, %v", state, err)
	}
	var count int
	if err := w.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs r JOIN sessions s ON s.id=r.session_id WHERE s.task_id=$1", task.Id).Scan(&count); err != nil || count != 4 {
		t.Errorf("runs = %d, want one failure, two rejections and one success, %v", count, err)
	}
}

func TestOldLeaseCannotSignOutCodex(t *testing.T) {
	w := newWorldOf(t, 1, gen.Codex)
	w.script(agentEntry{Mode: "gate_ok", Result: questionsResult, NoCommit: true}, ok(questionsResult))
	task := w.newTask("Old lease")
	var id uuid.UUID
	var lease int64
	w.eventually("running Codex", func() bool {
		return w.pool.QueryRow(t.Context(), "SELECT current_run_id,lease FROM tasks WHERE id=$1 AND step_status='running'", task.Id).Scan(&id, &lease) == nil
	})
	if err := w.srv.app.Engine.Reports().RunFinished(t.Context(), id, engine.RunFinished{Lease: lease - 1, SignedOut: true}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := w.pool.QueryRow(t.Context(), "SELECT sign_in_state FROM runner_capacities WHERE runner_id=$1", w.runner.Id).Scan(&state); err != nil || state == "signed_out" {
		t.Errorf("login after old lease = %q, %v", state, err)
	}
	if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverPushAfterRunnerLoss(t *testing.T) {
	for _, mode := range []string{"double_commit", "direct_push"} {
		for _, changed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/changed=%t", mode, changed), func(t *testing.T) {
				w := newWorld(t, 1)
				w.script(ok(result("no_questions", "Ready.")), ok(namedPlanResult), agentEntry{Mode: mode, Result: result("implemented", "Two commits.")}, agentEntry{Mode: "hang"})
				task := w.newTask("Recover two commits")
				planned := w.waitAt(task.Id, "plan_approval", "waiting_for_person")
				hook := filepath.Join(w.bare, "hooks", "post-receive")
				if err := os.MkdirAll(filepath.Dir(hook), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch pushed\ni=0\nwhile test ! -f release && test $i -lt 600; do sleep 0.1; i=$((i+1)); done\n"), 0o700); err != nil { //nolint:gosec // Git requires an executable hook.
					t.Fatal(err)
				}
				release := func() {
					if err := os.WriteFile(filepath.Join(w.bare, "release"), nil, 0o600); err != nil {
						t.Error(err)
					}
				}
				defer release()
				w.respond(planned, map[string]any{"outcome": "approve"})
				w.eventually("post-receive", func() bool { _, err := os.Stat(filepath.Join(w.bare, "pushed")); return err == nil })
				git := func(args ...string) string { return strings.TrimSpace(testutil.Git(t, w.bare, args...)) }
				tip := git("rev-parse", planned.Branch)
				if git("rev-list", "--count", "main.."+tip) != "2" {
					t.Fatal("expected two commits before loss")
				}
				if changed {
					other := t.TempDir()
					testutil.Git(t, other, "clone", "--branch", planned.Branch, w.bare, ".")
					testutil.Git(t, other, "commit", "--allow-empty", "-m", "another author")
					tip = strings.TrimSpace(testutil.Git(t, other, "rev-parse", "HEAD"))
					git("fetch", other, "HEAD:refs/heads/"+planned.Branch)
				}
				w.replaceLostRunner(planned, release)
				if changed {
					w.waitBranchFailure(task.Id, tip)
					if w.starts() != 3 {
						t.Fatal("agent started on a changed tip")
					}
				} else {
					w.eventually("replacement agent", func() bool { return w.starts() == 4 })
					dir, err := w.run.ws.WorktreeDir(task.Id)
					if err != nil {
						t.Fatal(err)
					}
					if got := strings.TrimSpace(testutil.Git(t, dir, "rev-parse", "HEAD")); got != tip {
						t.Fatalf("started at %s, want %s", got, tip)
					}
				}
				if git("rev-parse", planned.Branch) != tip {
					t.Fatal("remote changed during recovery")
				}
			})
		}
	}
}

func TestForeignBranchBeforeFirstRun(t *testing.T) {
	w := newWorld(t, 1)
	testutil.Git(t, w.bare, "branch", "feat/taken", "main")
	task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": "Collision", "description": "Example", "branch": "feat/taken"}, http.StatusCreated)
	w.waitBranchFailure(task.Id, "open Edit task")
	if w.starts() != 0 || testutil.Git(t, w.bare, "rev-parse", "feat/taken") != testutil.Git(t, w.bare, "rev-parse", "main") {
		t.Fatal("the foreign branch was used")
	}
}

func TestPushWithoutPlanUsesNamedBranch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		research bool
		foreign  bool
	}{
		{"direct", false, false},
		{"shortcut", true, false},
		{"equal", true, true},
		{"behind", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const name = "fix/save-draft"
			research := tc.research
			w := newWorldOf(t, 1, gen.Codex)
			var original string
			if tc.foreign {
				testutil.Git(t, w.bare, "branch", name, "main")
				original = testutil.Git(t, w.bare, "rev-parse", name)
				if tc.name == "behind" {
					dir := t.TempDir()
					testutil.Git(t, ".", "clone", "--quiet", w.bare, dir)
					testutil.Git(t, dir, "commit", "--allow-empty", "-m", "docs: advance main")
					testutil.Git(t, dir, "push", "origin", "HEAD:main")
				}
			}
			var steps []any
			var entries []agentEntry
			if research {
				steps = append(steps, map[string]any{
					"key": "research", "name": "Research", "type": "agent",
					"agent":    map[string]any{"instruction": "Read the task.", "push": false},
					"outcomes": []any{map[string]any{"key": "small", "to": "implement"}},
				})
				entries = append(entries, agentEntry{Mode: "ok_no_commit", Result: result("small", "Small change.")})
			}
			steps = append(steps, map[string]any{
				"key": "implement", "name": "Implement", "type": "agent",
				"agent":    map[string]any{"instruction": "Make the change."},
				"outcomes": []any{map[string]any{"key": "implemented", "to": "done"}},
			})
			wf := post[gen.Workflow](w, "/workflows", map[string]any{"name": "shortcut", "steps": steps}, http.StatusCreated)
			if status, data := w.do(http.MethodPatch, "/projects/"+w.project.Id.String(), map[string]any{"workflow_id": wf.Id}); status != http.StatusOK {
				t.Fatalf("project: %d %s", status, data)
			}
			w.script(append(entries, ok(result("implemented", "Built it.")))...)
			task := w.newTask("fix(app): Save draft")
			if tc.foreign {
				w.waitBranchFailure(task.Id, "does not belong to this task")
				if w.starts() != 1 || testutil.Git(t, w.bare, "rev-parse", name) != original {
					t.Fatal("Implement started or the foreign branch moved")
				}
				return
			}
			got := w.waitState(task.Id, "done")
			if research && !strings.Contains(w.brief(1), "Task branch: "+task.Branch+".") {
				t.Error("Research lost the temporary branch")
			}
			if got.Branch != name || !got.BranchPushed || !strings.Contains(w.brief(len(entries)+1), "Task branch: "+name+".") {
				t.Fatalf("branch %q pushed %v", got.Branch, got.BranchPushed)
			}
			if refs := w.remoteBranches(); len(refs) != 1 || refs[0] != name || w.branchOnRemote(task.Number) {
				t.Fatalf("remote branches %v", refs)
			}
			tip := strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "refs/heads/"+name))
			if got.Handover.PushedCommit == nil || *got.Handover.PushedCommit != tip {
				t.Fatalf("handover commit %v, want %s", got.Handover.PushedCommit, tip)
			}
		})
	}
}

func TestVerifiedEmptyTask(t *testing.T) {
	for _, name := range []string{workflow.DefaultWorkflowName, workflow.WaitForMergeWorkflowName} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, 2)
			var workflowID uuid.UUID
			for _, item := range get[gen.WorkflowList](w, "/workflows").Items {
				if item.Name == name {
					workflowID = item.Id
				}
			}
			script := ghScript()
			script.Pulls = []ghStep{{Stdout: "[]"}}
			testutil.WriteGHScript(t, w.ghDir, script)
			const reason = "The repository already has the requested setting."
			plan := strings.Replace(namedPlanResult, "Add the cursor.", `Verify the setting.\nPR settings: {\"labels\":[],\"draft\":false}`, 1)
			read := func(res string) agentEntry { return agentEntry{Mode: "ok_no_commit", Result: res} }
			w.script(read(result("no_questions", "Clear.")), read(plan), read(result("implemented", `PR public: {"reason":"`+reason+`"}`)), read(result("approved", "PR verified empty")), read(result("approved", "Safe.")))
			task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "workflow_id": workflowID, "title": "Verify a setting"}, http.StatusCreated)
			w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve", "comment": "looks good"})
			post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "Thank you for checking."}, http.StatusCreated)
			got := w.waitState(task.Id, "done")
			if got.PullRequestUrl != nil || got.BranchPushed || w.starts() != 5 {
				t.Fatalf("unexpected publication, starts %d", w.starts())
			}
			for _, c := range w.comments(task.Id) {
				if c.Body == reason {
					return
				}
			}
			t.Fatal("missing verification reason")
		})
	}
}

func customPublication(w *world, mode string) gen.Workflow {
	copied := post[gen.Workflow](w, "/workflows/"+w.project.WorkflowId.String()+"/copy", map[string]any{"name": "Copy"}, http.StatusCreated)
	for i, step := range copied.Steps {
		if mode == "disabled renamed" && step.Key == "plan_approval" {
			copied.Steps[i].Key = "accept_plan"
		}
		if step.Key == "open_pr" {
			if step.Agent.RunnerPublication == nil || !*step.Agent.RunnerPublication {
				w.t.Fatal("copy lost opt-in")
			}
			if mode == "disabled" || mode == "disabled renamed" || mode == "agent responses" {
				step.Agent.RunnerPublication = nil
			} else {
				step.Agent.Instruction = "Publish reviewed work."
			}
		}
	}
	if strings.HasPrefix(mode, "disabled") {
		i := slices.IndexFunc(copied.Steps, func(s gen.Step) bool { return s.Key == "plan_approval" || s.Key == "accept_plan" })
		second := copied.Steps[i]
		second.Key = "confirm_work"
		copied.Steps = slices.Insert(copied.Steps, i+1, second)
	}
	if mode == "responses" || mode == "agent responses" {
		i := slices.IndexFunc(copied.Steps, func(s gen.Step) bool { return s.Key == "plan_approval" })
		ask := gen.Step{Key: "ask", Name: "Ask", Type: "agent", Agent: &gen.AgentStep{Instruction: "Ask about paging."}, Outcomes: []gen.Outcome{{Key: "questions", To: "next"}}}
		answers := gen.Step{Key: "reply", Name: "Answers", Type: "human", Human: &gen.HumanStep{Kind: "answers"}, Outcomes: []gen.Outcome{{Key: "answered", To: "next"}}}
		action := gen.Step{Key: "action", Name: "Action", Type: "human", Human: &gen.HumanStep{Kind: "action"}, Outcomes: []gen.Outcome{{Key: "done", To: "next"}}}
		copied.Steps = slices.Insert(copied.Steps, i+1, ask, answers, action)
	}
	if mode == "no approval" {
		copied.Steps = slices.DeleteFunc(copied.Steps, func(step gen.Step) bool { return step.Key == "plan_approval" })
	}
	status, data := w.do(http.MethodPut, "/workflows/"+copied.Id.String(), map[string]any{"name": copied.Name, "steps": copied.Steps, "rules": copied.Rules, "version": copied.Version})
	if status != http.StatusOK {
		w.t.Fatalf("save copy: %d %.500s", status, data)
	}
	return copied
}

func TestPublicationCopyUsesAgent(t *testing.T) {
	for _, tc := range []struct{ name, direction string }{
		{"draft", "draft"},
		{"hold", "Do not create a PR yet"},
		{"intervening", "draft"},
		{"second approval", "Open the PR on January 15."},
		{"second draft", "draft"},
		{"legacy", "Do not create a PR yet"},
		{"legacy renamed", "Do not create a PR yet"},
		{"legacy renamed orchestrator", "Do not create a PR yet"},
		{"orchestrator", "draft"},
		{"second until", "Please wait until Friday."},
		{"second hold", "Hold this until Friday."},
		{"second German", "Bitte warte bis Freitag."},
		{"second wait", "Please wait."},
		{"second report", "All tests passed on the release branch. Not before Friday."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			direction := tc.direction
			want := []string{direction}
			w := newWorld(t, 2)
			mode, approval := "disabled", "plan_approval"
			renamed := strings.HasPrefix(tc.name, "legacy renamed")
			if renamed || tc.name == "hold" || tc.name == "intervening" {
				mode, approval = "disabled renamed", "accept_plan"
			}
			copied := customPublication(w, mode)
			plan := strings.Replace(namedPlanResult, "Add the cursor.", `Add the cursor.\nPR settings: {\"labels\":[],\"draft\":false}`, 1)
			implement := ok(result("implemented", `PR public: {"summary":"Added pagination","why":"Large lists","tests":"Passed"}`))
			if renamed {
				implement.Mode = "gate_ok"
			}
			w.script(ok(result("no_questions", "Clear.")), ok(plan), implement, ok(result("approved", "PR verified")), ok(result("approved", "Safe.")), ok(openedResult))
			task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "workflow_id": copied.Id, "title": "Add pagination"}, http.StatusCreated)
			first := w.waitAt(task.Id, approval, "waiting_for_person")
			if tc.name == "legacy" || renamed {
				post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "ready"}, http.StatusCreated)
			}
			firstComment := direction + "\nPR settings: {\"labels\":[\"docs\"],\"draft\":true}"
			if strings.HasPrefix(tc.name, "second ") {
				firstComment = strings.TrimPrefix(firstComment, direction+"\n")
			}
			if renamed {
				firstComment = ""
			}
			w.respond(first, map[string]any{"outcome": "approve", "comment": firstComment})
			second := w.waitAt(task.Id, "confirm_work", "waiting_for_person")
			settings := `{"Labels":["docs"],"Draft":true}`
			if tc.name == "intervening" {
				direction = "Hold the PR"
				want = append(want, direction)
				post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": direction}, http.StatusCreated)
			}
			if tc.name == "legacy" || tc.name == "orchestrator" {
				settings = `{"Labels":null,"Draft":false}`
				if _, err := w.pool.Exec(t.Context(), "DELETE FROM task_publications WHERE task_id=$1", task.Id); err != nil {
					t.Fatal(err)
				}
				if tc.name == "orchestrator" {
					if _, err := w.pool.Exec(t.Context(), "UPDATE comments SET by_orchestrator=true,user_id=NULL WHERE task_id=$1 AND kind='response'", task.Id); err != nil {
						t.Fatal(err)
					}
				}
			}
			secondComment := ""
			if strings.HasPrefix(tc.name, "second ") {
				secondComment = direction + "\nPR settings: {\"labels\":[],\"draft\":false}"
			}
			if renamed {
				post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "draft"}, http.StatusCreated)
				secondComment = direction
			}
			w.respond(second, map[string]any{"outcome": "approve", "comment": secondComment})
			if renamed {
				w.eventually("implementation", func() bool { return w.starts() == 3 })
				settings = `{"Labels":null,"Draft":false}`
				if _, err := w.pool.Exec(t.Context(), "DELETE FROM task_publications WHERE task_id=$1", task.Id); err != nil {
					t.Fatal(err)
				}
				if tc.name == "legacy renamed orchestrator" {
					if _, err := w.pool.Exec(t.Context(), "UPDATE comments SET by_orchestrator=true,user_id=NULL WHERE task_id=$1 AND kind='response' AND step_key='confirm_work'", task.Id); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := w.waitState(task.Id, "done")
			switch tc.name {
			case "legacy renamed":
				want = []string{"draft", direction}
			case "legacy renamed orchestrator":
				want = []string{"draft"}
			}
			data, _ := json.Marshal(want)
			if renamed {
				var hash string
				if err := w.pool.QueryRow(t.Context(), "SELECT evidence->>'RunDirections' FROM task_publications WHERE task_id=$1", task.Id).Scan(&hash); err != nil || hash != fmt.Sprintf("%x", sha256.Sum256(data)) {
					t.Fatalf("recovered directions differ from %s: %v", data, err)
				}
			}
			assertAgentOpening(w, task.Id, 1)
			if got.PullRequestUrl == nil || *got.PullRequestUrl != pullRequest || w.starts() != 6 || !strings.Contains(w.brief(6), "Push the task branch and open the pull request") {
				t.Fatal("copy did not use its Open PR agent")
			}
			if !strings.Contains(w.brief(6), settings) || strings.Contains(w.brief(6), string(data)) == (tc.name == "orchestrator") {
				t.Fatal("agent lost personal approval")
			}
		})
	}
}

// personalHolds ask to wait without naming the pull request.
var personalHolds = []string{
	"Please wait until Friday.",
	"Hold this until Friday.",
	"Bitte warte bis Freitag.",
	"Please wait.",
	"All tests passed on the release branch.\nNot before Friday.",
}

func respondWithHolds(w *world, id uuid.UUID) {
	w.t.Helper()
	w.respond(w.waitAt(id, "reply", "waiting_for_person"), map[string]any{
		"outcome": "answered", "comment": personalHolds[0],
		"answers": []map[string]any{{"question_id": "q1", "answer": personalHolds[0]}},
	})
	w.respond(w.waitAt(id, "action", "waiting_for_person"), map[string]any{"outcome": "done", "comment": personalHolds[1]})
	var count int
	err := w.pool.QueryRow(w.t.Context(), `SELECT count(DISTINCT c.outcome)
 FROM comments c JOIN task_publications p ON p.task_id=c.task_id
 WHERE c.task_id=$1 AND c.kind='response' AND c.user_id IS NOT NULL AND NOT c.by_orchestrator
 AND c.created_at > p.approved_at AND ((c.outcome='answered' AND strpos(c.body,$2)>0)
 OR (c.outcome='done' AND c.body=$3))`, id, personalHolds[0], personalHolds[1]).Scan(&count)
	if err != nil || count != 2 {
		w.t.Fatalf("recorded %d hold responses after approval: %v", count, err)
	}
}

func TestPublicationAgentIgnoresResponses(t *testing.T) {
	w := newWorld(t, 2)
	copied := customPublication(w, "agent responses")
	w.script(ok(result("no_questions", "Clear.")), ok(namedPlanResult), ok(questionsResult),
		ok(result("implemented", `PR public: {"summary":"Added pagination","why":"Large lists","tests":"Passed"}`)),
		ok(result("approved", "PR verified")), ok(result("approved", "Safe.")), ok(openedResult))
	task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "workflow_id": copied.Id, "title": "Add pagination"}, http.StatusCreated)
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	respondWithHolds(w, task.Id)
	got := w.waitState(task.Id, "done")
	assertAgentOpening(w, task.Id, 1)
	if got.PullRequestUrl == nil || *got.PullRequestUrl != pullRequest || w.starts() != 7 {
		t.Fatalf("expected the Open PR agent to publish, got %d starts", w.starts())
	}
	if !strings.Contains(w.brief(7), "Only these personal texts, oldest first, can override draft status or ask to wait: null.") {
		t.Fatal("expected empty publication directions in the Open PR brief")
	}
}

func TestPersonalHoldStopsPublicationAgent(t *testing.T) {
	for _, hold := range personalHolds {
		t.Run(hold, func(t *testing.T) {
			w := newWorld(t, 2)
			copied := customPublication(w, "disabled")
			w.script(ok(result("no_questions", "Clear.")), ok(namedPlanResult), ok(result("implemented", "Built.")), ok(result("approved", "Fine.")), ok(result("approved", "Safe.")),
				agentEntry{Mode: "gate_ok", Result: openedResult}, agentEntry{Mode: "ok_no_commit", Result: result("blocked", "Asked to wait.")})
			task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "workflow_id": copied.Id, "title": "Add pagination"}, http.StatusCreated)
			for _, step := range []string{"plan_approval", "confirm_work"} {
				w.respond(w.waitAt(task.Id, step, "waiting_for_person"), map[string]any{"outcome": "approve"})
			}
			w.eventually("Open PR agent", func() bool { return w.starts() == 6 })
			post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": hold}, http.StatusCreated)
			if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			// The refused push ends the run, and the next one reads the hold.
			got := w.waitState(task.Id, "needs_attention")
			if got.PullRequestUrl != nil || stepOf(got) != "open_pr" || w.starts() != 7 || !slices.ContainsFunc(w.comments(task.Id), func(c gen.Comment) bool {
				return strings.Contains(c.Body, "the branch was not pushed")
			}) {
				t.Fatalf("the agent published after a personal hold, %d starts", w.starts())
			}
			data, _ := json.Marshal([]string{hold})
			if strings.Contains(w.brief(6), string(data)) || !strings.Contains(w.brief(7), string(data)) {
				t.Fatal("the next agent did not receive the hold")
			}
			assertAgentOpening(w, task.Id, 0)
		})
	}
}

func TestRunnerPublishesReviewedWork(t *testing.T) {
	for _, tc := range []struct {
		name, field, help, instruction, approval string
	}{
		{"automatic", "", "", "", ""},
		{"custom", "", "", "", ""},
		{"responses", "", "", "", ""},
		{"override", "", "", "", `PR settings: {"labels":["docs"],"draft":false}`},
		{"changed direction", "", "", "", "draft"},
		{"before missing approval", "", "", "", "draft"},
		{"before mismatched approval", "", "", "", "draft"},
		{"before pending push", "", "", "", "draft"},
		{"before stale lease", "", "", "", "draft"},
		{"hold 0", "", "", "", "draft"},
		{"hold 1", "", "", "", "draft"},
		{"hold 2", "", "", "", "draft"},
		{"hold 3", "", "", "", "draft"},
		{"hold 4", "", "", "", "draft"},
		{"edited request", "", "", "", ""},
		{"helper 0", "", "blocked", "", personalHolds[0]},
		{"helper 1", "", "blocked", "", personalHolds[1]},
		{"helper 2", "", "blocked", "", personalHolds[2]},
		{"helper 3", "", "blocked", "", personalHolds[3]},
		{"helper 4", "", "blocked", "", personalHolds[4]},
		{"helper then draft", "", "blocked", "", "Please wait until Friday."},
		{"missing approval", "", "", "", "draft"},
		{"mismatched approval", "", "", "", "draft"},
		{"pending push", "", "", "", "draft"},
		{"stale lease", "", "", "", "draft"},
		{"helper opened", "", "ready", "", "Please delay opening the PR"},
		{"helper edited", "", "ready", "", ""},
		{"neutral", "", "ready", "Interpret only these personal texts", "Thanks for the update."},
		{"no approval", "", "", "", ""},
		{"prepared retry", "", "rebase", "quick compile", ""},
		{"keep draft", "", "", "", "draft"},
		{"title", `,"needsTitle":true`, "feat: add pagination", "only a compliant public pull request title", ""},
		{"draft", "", "ready", "Interpret only these personal texts", "Make this a draft for now."},
		{"pictures", `,"pictures":true`, `{"attachments":[],"note":"Capture failed for private-view.png."}`, "For missing views try the project's existing capture procedure", ""},
		{"missing public text", "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var created, draft, waiting, merged, labeled, injected atomic.Bool
			fault, beforeCreate := strings.CutPrefix(tc.name, "before ")
			change := map[string]string{"changed direction": "ready", "edited request": personalHolds[0]}[tc.name]
			if i, ok := strings.CutPrefix(tc.name, "hold "); ok {
				change = personalHolds[i[0]-'0']
			}
			invalidate := map[string]string{
				"missing approval":    "UPDATE task_step_counters SET approval_outcome=NULL WHERE step_key='security'",
				"mismatched approval": "UPDATE task_step_counters SET approval_identity='other' WHERE step_key='review'",
				"pending push":        "UPDATE tasks SET push_confirmed_commit=pushed_commit",
				"stale lease":         "UPDATE tasks SET lease=lease+1",
			}[fault]
			editing := tc.name == "edited request"
			deny := change != "" || invalidate != ""
			wantDraft := tc.name == "keep draft" || tc.name == "no approval" || deny && !editing
			custom := tc.name == "responses" || tc.name == "custom" || editing || tc.name == "override" || wantDraft || strings.HasPrefix(tc.name, "helper ")
			w := newWorldWithClock(t, 2, gen.Claude, nil, func(w *world) {
				w.boxed = tc.help != ""
				other := w.ghExec
				var pr string
				var advances int
				w.ghExec = func(ctx context.Context, name string, args ...string) (checks.Output, error) {
					if name == "gh" && slices.Equal(args, []string{"api", "repos/example/shop/pulls?state=open&head=example%3Afeat%2Fsome-change"}) {
						if pr == "" {
							// An interrupted run can retry with a fresh lease before the test observes it.
							if beforeCreate && (fault == "stale lease" || !injected.Load()) {
								if _, err := w.pool.Exec(ctx, invalidate); err != nil {
									return checks.Output{}, err
								}
								injected.Store(true)
							}
							if tc.name == "prepared retry" && (advances == 0 || advances == 1 && w.starts() == 6) {
								dir := t.TempDir()
								testutil.Git(t, dir, "clone", w.bare, "other")
								clone := filepath.Join(dir, "other")
								testutil.Git(t, clone, "commit", "--allow-empty", "-m", "fix: advance main")
								testutil.Git(t, clone, "push", "origin", "main")
								advances++
							}
							return checks.Output{Stdout: "[]"}, nil
						}
						return checks.Output{Stdout: pr}, nil
					}
					if name == "gh" && custom && slices.Equal(args, []string{"api", "repos/example/shop/labels/docs"}) {
						// A settings line in a later comment changes nothing.
						body := `PR settings: {"labels":["other"],"draft":true}`
						if change != "" {
							body = change
						}
						if invalidate != "" {
							if _, err := w.pool.Exec(ctx, invalidate); err != nil {
								return checks.Output{}, err
							}
						} else if tc.name == "custom" || editing {
							if _, err := w.pool.Exec(ctx, "UPDATE comments SET body=$1,updated_at=now() WHERE kind='comment'", body); err != nil {
								return checks.Output{}, err
							}
						} else if _, err := w.pool.Exec(ctx, "INSERT INTO comments (task_id,kind,user_id,body) SELECT id,'comment',created_by_user_id,$1 FROM tasks WHERE title='Add pagination'", body); err != nil {
							return checks.Output{}, err
						}
						injected.Store(true)
						return checks.Output{Stdout: `{"name":"docs"}`}, nil
					}
					if name == "gh" && slices.Equal(args, []string{"api", "--method", "POST", "repos/example/shop/issues/7/labels", "-f", "labels[]=docs"}) {
						labeled.Store(true)
						return checks.Output{Stdout: "[]"}, nil
					}
					// How often the runner reads a draft depends on the speed of the host, so the
					// answers follow the state and not the number of the call.
					if name == "gh" && wantDraft && len(args) == 5 && args[0] == "pr" && args[1] == "view" && strings.Contains(args[4], "isDraft") {
						state, isDraft := "OPEN", draft.Load()
						if merged.Load() {
							state = "MERGED"
						}
						if isDraft {
							waiting.Store(true)
						}
						return checks.Output{Stdout: fmt.Sprintf(`{"state":%q,"isDraft":%t,"title":"feat: x","headRefOid":"abc123","body":"Why."}`, state, isDraft)}, nil
					}
					if name == "gh" && wantDraft && len(args) > 2 && args[0] == "pr" && args[1] == "merge" {
						if draft.Load() {
							return checks.Output{Stderr: "the pull request is still a draft", ExitCode: 1}, nil
						}
						out, err := other(ctx, name, args...)
						merged.Store(err == nil && out.ExitCode == 0)
						return out, err
					}
					if name == "gh" && len(args) >= 12 && args[1] == "create" {
						created.Store(true)
						draft.Store(len(args) == 13 && args[12] == "--draft")
						if draft.Load() != wantDraft {
							return checks.Output{ExitCode: 1}, nil
						}
						head := strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "refs/heads/feat/some-change"))
						if tc.name == "title" && args[9] != "feat: add pagination" || pr != "" || strings.Contains(args[11], "git diff passed") || strings.Contains(args[11], "private") || !strings.Contains(args[11], "Passed") {
							return checks.Output{ExitCode: 1}, nil
						}
						pr = fmt.Sprintf(`[{"html_url":%q,"number":7,"state":"open","title":%q,"body":%q,"head":{"ref":"feat/some-change","sha":%q,"repo":{"full_name":"example/shop"}},"base":{"ref":"main","repo":{"full_name":"example/shop"}}}]`, pullRequest, args[9], args[11], head)
						if draft.Load() {
							pr = strings.Replace(pr, `"state":"open"`, `"state":"open","draft":true`, 1)
						}
						return checks.Output{Stdout: pullRequest}, nil
					}
					return other(ctx, name, args...)
				}
			})
			plan := strings.Replace(namedPlanResult, "Add the cursor.", `Add the cursor.\nPR settings: {\"labels\":[],\"draft\":false}`, 1)
			public := `PR public: {"summary":"Added pagination","why":"Large lists","tests":"Passed"` + tc.field + "}"
			review := "PR verified"
			if tc.name == "missing public text" {
				review = `PR verified: {"summary":"Added pagination","why":"Large lists","tests":"Passed"}`
				public = `PR public: {"summary":"Added pagination","why":"Large lists"}`
			}
			if tc.name == "pictures" {
				public = "PR pictures: private-view.png before abc, demo list\n" + public
			}
			entries := []agentEntry{ok(result("no_questions", "Clear.")), ok(plan), ok(result("implemented", "private\n"+public)), ok(result("approved", review)), ok(result("approved", "private"))}
			beforePublication := len(entries)
			switch {
			case tc.name == "responses":
				entries = slices.Insert(entries, 2, ok(questionsResult))
				beforePublication++
			case tc.name == "no approval":
				entries[0] = ok(strings.Replace(questionsResult, "Which kind?", "ready", 1))
			case tc.help == "blocked":
				entries = append(entries, agentEntry{Mode: "ok_no_commit", Result: result("blocked", "Wait to open the PR.")})
			case tc.name == "helper opened":
				entries = append(entries, agentEntry{Mode: "ok_no_commit", Result: openedResult})
			case tc.name == "helper edited":
				entries = append(entries, agentEntry{Mode: "gate_ok", NoCommit: true, Result: result("prepared", "ready")}, agentEntry{Mode: "ok_no_commit", Result: result("prepared", "ready")})
			case tc.name == "prepared retry":
				testutil.SignWith(t, testutil.SigningKey(t, t.TempDir()))
				entries = append(entries, agentEntry{Mode: "prepare_publication"}, agentEntry{Mode: "prepare_publication"})
			case tc.help != "":
				entries = append(entries, agentEntry{Mode: "ok_no_commit", Result: result("prepared", tc.help)})
			}
			w.script(entries...)
			var task gen.Task
			if custom {
				copied := customPublication(w, tc.name)
				task = post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "workflow_id": copied.Id, "title": "Add pagination", "description": fmt.Sprintf("Add it.\nPR settings: {\"labels\":[\"%s\"],\"draft\":%t}", map[bool]string{true: "old", false: "docs"}[tc.name == "override"], tc.name == "no approval" || tc.name == "override")}, http.StatusCreated)
				if !editing && tc.name != "no approval" {
					post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "I checked the PR today"}, http.StatusCreated)
				}
			} else {
				task = w.newTask("Add pagination")
			}
			if tc.name == "no approval" {
				w.respond(w.waitAt(task.Id, "answers", "waiting_for_person"), map[string]any{"outcome": "answered", "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}}})
			} else {
				w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve", "comment": tc.approval})
			}
			if tc.name == "responses" {
				respondWithHolds(w, task.Id)
			}
			if editing {
				post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "ready"}, http.StatusCreated)
			}
			if tc.name == "draft" {
				post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "Actually, please mark it ready now."}, http.StatusCreated)
			}
			if tc.name == "helper then draft" {
				post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "draft"}, http.StatusCreated)
			}
			if strings.HasPrefix(tc.name, "helper ") {
				if tc.name == "helper edited" {
					c := post[gen.Comment](w, "/tasks/"+task.Id.String()+"/comments", map[string]any{"body": "Bitte den PR vorerst nicht öffnen"}, http.StatusCreated)
					w.eventually("draft helper", func() bool { return w.starts() == 6 })
					if _, err := w.pool.Exec(t.Context(), "UPDATE comments SET body='Thanks.', updated_at=now() WHERE id=$1", c.Id); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				got := w.waitState(task.Id, "needs_attention")
				texts := []string{tc.approval}
				if tc.name == "helper then draft" {
					texts = append(texts, "draft")
				}
				data, _ := json.Marshal(texts)
				if tc.help == "blocked" && (w.starts() != 6 || !strings.Contains(w.brief(6), string(data)) || !strings.Contains(w.brief(6), "asks to wait")) {
					t.Fatal("helper did not receive the hold request")
				}
				if got.PullRequestUrl != nil || stepOf(got) != "open_pr" || created.Load() || labeled.Load() {
					t.Fatal("helper published")
				}
				if tc.name == "helper edited" {
					// The next helper reads the edited text and the runner publishes.
					post[gen.Task](w, "/tasks/"+task.Id.String()+"/retry", nil, http.StatusOK)
					if got := w.waitState(task.Id, "done"); got.PullRequestUrl == nil || w.starts() != 7 || !strings.Contains(w.brief(7), `["Thanks."]`) {
						t.Fatalf("the edited text was not read again, %d starts", w.starts())
					}
				}
				assertAgentOpening(w, task.Id, 0)
				return
			}
			if deny {
				if fault == "stale lease" {
					w.eventually("stale run ended", func() bool {
						var lost bool
						if err := w.pool.QueryRow(t.Context(), `SELECT EXISTS (
 SELECT 1 FROM runs r JOIN sessions s ON s.id=r.session_id
 WHERE s.task_id=$1 AND s.step_key='open_pr' AND r.state='lost'
 )`, task.Id).Scan(&lost); err != nil {
							t.Fatal(err)
						}
						return lost
					})
				} else {
					got := w.waitState(task.Id, "needs_attention")
					want := "GitHub did not confirm the reviewed pull request"
					if change != "" {
						want = "The personal publication directions changed."
					}
					if got.PullRequestUrl != nil || stepOf(got) != "open_pr" || !slices.ContainsFunc(w.comments(task.Id), func(c gen.Comment) bool {
						return strings.Contains(c.Body, want)
					}) {
						t.Fatal("missing publication refusal")
					}
				}
				if created.Load() == beforeCreate {
					t.Fatalf("unexpected creation status before refusal: %v", created.Load())
				}
				if !injected.Load() {
					t.Fatal("write confirmation was not exercised")
				}
				if labeled.Load() {
					t.Fatal("wrote labels after confirmation became invalid")
				}
				return
			}
			if wantDraft {
				w.waitAt(task.Id, "merge", "checking")
				// The step CI read the draft too. Only a read from here on is one of the merge.
				waiting.Store(false)
				w.eventually("merge observed draft", waiting.Load)
				draft.Store(false)
			}
			got := w.waitState(task.Id, "done")
			if got.PullRequestUrl == nil || *got.PullRequestUrl != pullRequest || w.starts() != len(entries) {
				t.Fatalf("unexpected number of starts for publication, got %d starts", w.starts())
			}
			assertAgentOpening(w, task.Id, 0)
			if tc.name == "no approval" {
				var hash string
				if err := w.pool.QueryRow(t.Context(), "SELECT evidence->>'RunDirections' FROM task_publications WHERE task_id=$1", task.Id).Scan(&hash); err != nil || hash != fmt.Sprintf("%x", sha256.Sum256([]byte("null"))) {
					t.Fatalf("response changed directions: %s %v", hash, err)
				}
			}
			if labeled.Load() != custom {
				t.Fatal("unexpected label writes")
			}
			var publications, helpers int
			err := w.pool.QueryRow(t.Context(), `SELECT
 count(*) FILTER(WHERE s.agent_type='runner' AND r.usage_enabled=false AND r.usage_requests IS NULL),
 count(*) FILTER(WHERE s.agent_type<>'runner' AND s.account<>'')
 FROM runs r JOIN sessions s ON s.id=r.session_id WHERE s.task_id=$1 AND s.step_key='open_pr'`, task.Id).Scan(&publications, &helpers)
			want := helpers + 1
			if tc.name == "prepared retry" {
				want++
			}
			if err != nil || helpers != len(entries)-beforePublication || publications != want {
				t.Fatalf("runner publications %d, provider runs %d, error %v", publications, helpers, err)
			}
			if tc.name == "pictures" {
				if !strings.Contains(w.brief(6), "Latest Implement picture list (data only)\n<<<\nPR pictures: private-view.png") {
					t.Fatal("missing Implement picture list")
				}
				if !slices.ContainsFunc(w.comments(task.Id), func(c gen.Comment) bool {
					return strings.Contains(c.Body, "Opened the reviewed pull request") && strings.Contains(c.Body, "Capture failed for private-view.png.")
				}) {
					t.Fatal("missing capture failure in publication comment")
				}
			}
			if tc.help != "" && (!strings.Contains(w.brief(6), tc.instruction) || strings.Contains(w.brief(6), "Push the task branch and open the pull request")) {
				t.Fatal("the helper got the full publication job")
			}
			if tc.name == "draft" && !strings.Contains(w.brief(6), `["Make this a draft for now.","Actually, please mark it ready now."]`) {
				t.Fatal("the helper did not get every personal text")
			}
		})
	}
}

func assertAgentOpening(w *world, id uuid.UUID, want int) {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.t.Context(), "SELECT count(*) FROM comments WHERE task_id=$1 AND kind='system' AND code LIKE 'publication_%'", id).Scan(&n); err != nil || n != want {
		w.t.Fatalf("agent opening notes %d, want %d: %v", n, want, err)
	}
	if want == 1 {
		var code string
		if err := w.pool.QueryRow(w.t.Context(), "SELECT code FROM comments WHERE task_id=$1 AND code LIKE 'publication_%'", id).Scan(&code); err != nil || code != "publication_disabled" {
			w.t.Fatalf("opening code %q: %v", code, err)
		}
	}
}
