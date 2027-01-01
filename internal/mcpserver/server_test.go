// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

var (
	taskID   = uuid.MustParse("0192f0a0-0000-7000-8000-000000000042")
	msgID    = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000bb")
	reqID    = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000aa")
	runnerID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000c1")
	at       = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
)

// wantTools is the exact tool list. It has no tool that approves.
var wantTools = []string{
	"status", "projects_list", "project_show",
	"priority_groups_list", "priority_group_create", "priority_group_update", "priority_group_delete", "project_set_priority_group", "project_set_workflow",
	"list_provider_accounts", "add_provider_account", "update_provider_account", "remove_provider_account", "attach_provider_account", "detach_provider_account",
	"send_message", "list_messages", "orchestrator_rules", "orchestrator_notes",
	"tasks_list", "tasks_done", "task_show", "tasks_similar", "task_create", "task_respond", "task_comment", "task_level", "task_move", "task_rebind", "task_pass_on", "task_retry", "task_cancel", "task_opinions", "task_ask_models", "task_rounds", "task_usage", "task_update", "task_park", "task_hold", "task_end_hold", "task_start", "task_start_anyway", "task_reopen",
	"runs_list", "run_show", "run_recording", "run_stop", "runs_activity", "runs_endings", "runs_statistics", "runs_statistics_tasks",
	"activity_today", "activity_tasks", "activity_resources", "activity_limits", "activity_reading", "activity_orchestrator",
	"usage", "usage_series", "usage_external", "budgets", "scheduler",
	"releases_list", "release_show", "release_check", "task_set_target_release", "release_publish",
	"decisions_list", "decision_show", "project_concept",
	"sources_list", "incoming_list",
	"runners_list", "runner_show", "runner_metrics", "runner_enable", "runner_set", "runner_check_sign_in", "runner_disable", "runner_delete",
	"hosts_list", "host_show", "host_operation_show", "rentals_list", "rental_show", "runner_login_show",
	"workflows_list", "workflow_show", "workflow_set_run", "workflow_set_fallbacks", "workflow_clear_run",
	"workflow_set_timeout", "workflow_set_limits", "default_limits_set", "workflow_copy", "workflow_replace", "workflow_compare", "workflow_delete",
	"default_run_show", "default_run_set", "default_run_clear", "opinion_runs_set",
	"usage_reviews_list", "usage_review_show", "usage_review_run", "usage_review_create_task", "usage_review_settings_set",
	"orchestrator_show", "orchestrator_log",
	"orchestrator_brief", "orchestrator_message", "orchestrator_save_notes", "orchestrator_set_time", "orchestrator_drop_time", "orchestrator_close_question", "orchestrator_propose_rule",
}

type call struct{ method, path, query, body string }

type fakeAPI struct {
	// programMissing makes the last report of the runner lack every program.
	programMissing bool
	// inbox replaces the one item of the inbox.
	inbox *gen.InboxList
	// noBlockers is a server older than the list of what blocks runs.
	noBlockers bool
	mu         sync.Mutex
	calls      []call
	// problem answers every call of the path with a problem.
	problem map[string]gen.ErrorCode
	// fieldErrors are the field errors of those problems.
	fieldErrors []gen.FieldError
	// checkLimitedUntil is when the check of the task goes on.
	checkLimitedUntil *time.Time
	// keptReason is why the task is kept on its runner.
	keptReason *string
	// waitingReason is why the task waits, with unpushed work that keeps it.
	waitingReason *string
	// mergeHeld holds the merges of the project of the task.
	mergeHeld *time.Time
	// taskRunner binds the task to the runner.
	taskRunner bool
	// repeating are the checks the task repeats.
	repeating []string
	// recording is the terminal output of the run.
	recording []byte
	// webURL is the address of the task in the web app.
	webURL *string
}

var workflowID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000d1")

const settingsJSON = `{"default_run":{"provider":"claude"},"independent_family":true,` +
	`"suggestion_projects":{"tool":null,"prompt":null,"skill":null},"task_limits":{"cost_usd":5,"run_seconds":null,"runs":null}}`

func testWorkflow() gen.Workflow {
	opus := "opus"
	fallbacks := []gen.RunChoice{{Provider: gen.Codex}}
	return gen.Workflow{Id: workflowID, Name: "Default", Version: 3, Steps: []gen.Step{
		{Key: "review", Name: "Review", Type: "agent", Agent: &gen.AgentStep{Run: &gen.RunChoice{Provider: gen.Claude, Model: &opus}, Fallbacks: &fallbacks}},
		{Key: "approve", Name: "Approve", Type: "human", Human: &gen.HumanStep{Kind: gen.Approval}},
	}}
}

var projectID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f1")

var runID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e2")

func testSession() gen.Session {
	number := 42
	return gen.Session{
		Id: uuid.New(), TaskNumber: &number, StepKey: "implement", RunnerId: runnerID, RunnerName: "workstation",
		Projects: []gen.SessionProject{{Id: uuid.New(), Name: "shop"}},
		Runs:     []gen.Run{{Id: runID, State: gen.RunStateRunning, CreatedAt: at, StartedAt: &at, Plugins: &[]gen.RunPlugin{{Id: "a@m", Version: "1"}}, Skills: &[]string{}}},
	}
}

func (f *fakeAPI) last() call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	f.mu.Lock()
	f.calls = append(f.calls, call{r.Method, r.URL.Path, r.URL.RawQuery, b.String()})
	f.mu.Unlock()
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if code, ok := f.problem[r.URL.Path]; ok {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		p := gen.Problem{Type: "about:blank", Title: "The step changed", Status: 409, Code: code}
		if f.fieldErrors != nil {
			p.Errors = &f.fieldErrors
		}
		_ = json.NewEncoder(w).Encode(p)
		return
	}
	task := gen.Task{
		Id: taskID, Number: 42, Title: "Plan", State: gen.TaskStateActive, Priority: gen.PriorityNormal, CreatedAt: at, UpdatedAt: at, Actions: []gen.TaskAction{},
		PendingRequest: &gen.HumanRequest{Id: reqID, Kind: gen.Approval, Outcomes: []string{"approve", "reject"}},
	}
	switch p := r.URL.Path; {
	case strings.HasSuffix(p, "/opinions") && r.Method == http.MethodGet:
		reply(200, gen.OpinionRoundList{Items: []gen.OpinionRound{{Id: uuid.New(), TaskId: taskID, CreatedAt: at, ForApproval: true, State: gen.OpinionRoundStateCanceled}}})
	case p == "/v1/runs/statistics":
		reply(200, map[string]any{"totals": map[string]int{"automatic_returns": 4}})
	case p == "/v1/instance":
		label, color := "stage", gen.InstanceColor("orange")
		reply(200, gen.Instance{Label: &label, Color: &color})
	case p == "/v1/run-blockers" && f.noBlockers:
		reply(404, gen.Problem{Type: "about:blank", Title: "Not Found", Status: 404, Code: gen.NotFound})
	case p == "/v1/run-blockers":
		account := "claude-a"
		reply(200, gen.RunBlockerList{Items: []gen.RunBlocker{{Kind: gen.RunBlockerKindBillingUnknown, Account: &account}}})
	case p == "/v1/orchestrator":
		reply(200, gen.Orchestrator{})
	case p == "/v1/scheduler":
		reply(200, gen.Scheduler{RunningTasks: 24, Waiting: 3})
	case p == "/v1/inbox" && f.inbox != nil:
		reply(200, *f.inbox)
	case p == "/v1/inbox":
		reply(200, gen.InboxList{Total: 2, Items: []gen.InboxItem{
			{Task: &gen.TaskSummary{Number: 42, Title: "Plan"}, ProjectName: new("shop"), Reason: gen.InboxReasonHumanStep, WaitingSince: at},
			{Kind: gen.InboxKindProposal, Reason: gen.InboxReasonProposal, WaitingSince: at, Proposal: &gen.OrchestratorLogEntry{Operation: "createTask", Reason: "The docs lack it."}},
		}})
	case strings.HasPrefix(p, "/v1/projects/") && strings.Contains(p, "/releases/"):
		// One version for every state of the tag check.
		check := gen.ReleaseTagCheck{Available: true, State: gen.ReleaseTagCheckStatePending}
		reason := gen.ReleaseTagCheckFailureNoPermission
		switch {
		case strings.HasSuffix(p, "/releases/1.0.0"):
			check.State = gen.ReleaseTagCheckStateNone
		case strings.HasSuffix(p, "/releases/2.0.0"):
			check.State, check.Reason = gen.ReleaseTagCheckStateFailed, &reason
		case strings.HasSuffix(p, "/releases/3.0.0"):
			check.State = gen.ReleaseTagCheckStateDone
			check.Differences = []gen.ReleaseTagDifference{{Number: 5, Title: "moved"}}
		}
		why := "too large"
		reply(200, gen.ReleaseDetail{Release: "0.9.0", TagCheck: check, MovedOut: []gen.MovedOutTask{
			{Task: gen.TaskSummary{Number: 8, Title: "Moved on"}, MovedAt: at, MovedBy: gen.TaskHoldAuthor{ByOrchestrator: true}, Reason: &why},
		}})
	case p == "/v1/releases":
		reply(200, gen.ProjectReleaseList{Items: []gen.ProjectRelease{{ProjectId: projectID, ProjectName: "shop", Release: "next"}}})
	case strings.HasPrefix(p, "/v1/projects/") && strings.HasSuffix(p, "/releases"):
		reply(200, gen.ReleaseList{Items: []gen.Release{{Release: "0.9.0"}}})
	case p == "/v1/inbox/done":
		reply(200, gen.InboxDoneList{Total: 4, Items: []gen.InboxDoneItem{{Task: gen.TaskSummary{Number: 40, Title: "Done one"}, ProjectName: "shop", DoneAt: at}}})
	case p == "/v1/tasks/similar":
		reply(200, gen.SimilarTaskList{Items: []gen.SimilarTask{{Id: taskID, Number: 42, Title: "Plan", State: gen.TaskStateBacklog}}})
	case p == "/v1/tasks" && r.Method == http.MethodPost:
		created := task
		created.WebUrl = f.webURL
		created.LikelyDuplicate = &gen.SimilarTask{Id: taskID, Number: 7, Title: "Plan the work", State: gen.TaskStateBacklog}
		reply(201, created)
	case p == "/v1/tasks" && r.Method == http.MethodGet:
		reply(200, gen.TaskList{Items: []gen.TaskSummary{{Id: taskID, Number: 42, Title: "Plan"}}})
	case strings.HasPrefix(p, "/v1/tasks/") && strings.HasSuffix(p, "/comments"):
		reply(201, gen.Comment{Id: uuid.New(), Body: "x"})
	case strings.HasPrefix(p, "/v1/tasks/"):
		if f.taskRunner {
			task.RunnerId = &runnerID
		}
		if f.repeating != nil {
			task.RepeatingChecks = &f.repeating
		}
		task.CheckLimitedUntil = f.checkLimitedUntil
		task.MergeHeldSince = f.mergeHeld
		task.KeptOnRunnerReason = f.keptReason
		task.WaitingReason, task.WaitsWithUnpushedWork = f.waitingReason, f.waitingReason != nil
		reply(200, task)
	case p == "/v1/workflows":
		reply(200, gen.WorkflowList{Items: []gen.Workflow{testWorkflow()}})
	case p == "/v1/workflows/"+workflowID.String() && r.Method == http.MethodDelete:
		w.WriteHeader(204)
	case p == "/v1/workflows/"+workflowID.String():
		reply(200, testWorkflow())
	case p == "/v1/workflows/"+workflowID.String()+"/copy":
		reply(201, testWorkflow())
	case p == "/v1/workflows/"+workflowID.String()+"/compare":
		reply(200, gen.WorkflowComparison{Origin: gen.WorkflowOrigin{Name: "Default"}, Sections: []gen.WorkflowDiffSection{
			{Kind: gen.WorkflowDiffRules, Lines: []gen.WorkflowDiffLine{{Kind: gen.WorkflowDiffAdded, Text: "Mine."}}},
		}})
	case p == "/v1/settings":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(settingsJSON))
	case p == "/v1/runner-login":
		reply(200, gen.RunnerLogin{GhTokenSet: true, Plugins: []gen.HostSetupPlugin{}})
	case p == "/v1/hosts":
		reply(200, gen.HostList{Items: []gen.Host{testHost()}})
	case p == "/v1/hosts/"+hostID.String():
		reply(200, testHost())
	case p == "/v1/hosts/"+hostID.String()+"/operations/"+hostOpID.String():
		reply(200, gen.HostOperation{
			Id: hostOpID, HostId: hostID, Kind: gen.HostOperationKindCheck, State: gen.HostOperationStateSucceeded, StartedAt: at,
			Steps: []gen.HostStep{{Key: "connect", State: gen.HostStepStateSucceeded, Message: "connected"}},
		})
	case p == "/v1/rentals" && r.URL.Query().Get("state") == "ended":
		reply(200, gen.RentalList{Items: []gen.Rental{testRental("burst-0", gen.RentalEnded)}})
	case p == "/v1/rentals":
		reply(200, gen.RentalList{Items: []gen.Rental{testRental("burst-1", gen.RentalActive)}})
	case p == "/v1/rentals/"+rentalID.String():
		reply(200, testRental("burst-1", gen.RentalActive))
	case p == "/v1/runners":
		reply(200, gen.RunnerList{Items: []gen.Runner{f.runner()}})
	case strings.HasPrefix(p, "/v1/runners/"+runnerID.String()+"/metrics"):
		reply(200, gen.RunnerMetricsSeries{Range: "24h", Points: []gen.RunnerMetricsPoint{}})
	case p == "/v1/runners/"+runnerID.String()+"/sign-in-check":
		w.WriteHeader(http.StatusAccepted)
	case p == "/v1/runners/"+runnerID.String():
		reply(200, f.runner())
	case p == "/v1/provider-accounts" && r.Method == http.MethodGet:
		reply(200, gen.ProviderAccountList{Items: []gen.ProviderAccount{f.account()}})
	case p == "/v1/provider-accounts":
		reply(201, providerAccount())
	case strings.Contains(p, "/runners/") && r.Method == http.MethodPut:
		reply(200, providerAccount().Runners[0])
	case strings.HasPrefix(p, "/v1/provider-accounts/") && r.Method == http.MethodDelete:
		w.WriteHeader(204)
	case strings.HasPrefix(p, "/v1/provider-accounts/") && r.Method == http.MethodPatch:
		reply(200, providerAccount())
	case p == "/v1/orchestrator/messages" && r.Method == http.MethodGet:
		reply(200, gen.OrchestratorMessageList{Items: []gen.OrchestratorMessage{{Id: msgID, Body: "Fix it", CreatedAt: at}}})
	case p == "/v1/orchestrator/rules":
		reply(200, gen.OrchestratorRuleList{Items: []gen.OrchestratorRule{{Id: msgID, Text: "Ask first."}}})
	case p == "/v1/orchestrator/turns":
		reply(200, gen.OrchestratorTurnList{Items: []gen.OrchestratorTurn{{Id: msgID, Notes: &gen.OrchestratorNotes{Text: "Waiting for CI."}}}})
	case p == "/v1/orchestrator/messages":
		reply(201, gen.OrchestratorMessage{Id: msgID, Body: "Fix it", CreatedAt: at})
	case p == "/v1/projects":
		items := []gen.Project{{Id: uuid.New(), Name: "shop", RunnerIds: []uuid.UUID{}, PushRule: shopPushRule()}}
		if f.mergeHeld != nil {
			items[0].DefaultBranchChecks = &gen.DefaultBranchChecks{
				State: "red", RedChecks: []gen.RedCheck{{Name: "e2e"}}, MergeHold: &gen.MergeHold{Since: *f.mergeHeld},
			}
		}
		if f.inbox != nil {
			items[0].Id = projectID
		}
		if r.URL.Query().Get("archived") == "true" {
			items = append(items, gen.Project{Id: projectID, Name: "old-shop", Archived: true, RepositoryUrl: "git@github.com:example/old-shop.git", DefaultBranch: "main", RunnerIds: []uuid.UUID{}})
		}
		reply(200, gen.ProjectList{Items: items})
	case p == "/v1/sessions":
		reply(200, gen.SessionList{Items: []gen.Session{testSession()}})
	case p == "/v1/runs/"+runID.String()+"/recording":
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(f.recording)
	case p == "/v1/runs/"+runID.String()+"/stop":
		reply(200, gen.Run{Id: runID, State: gen.RunStateStopped})
	default:
		w.WriteHeader(404)
	}
}

// shopPushRule is the push rule of the project shop, with all three parts set.
func shopPushRule() gen.PushRule {
	return gen.PushRule{RequireSignoff: true, RequireSignature: true, BlockedPaths: []string{"secrets/", "*.pem"}}
}

func connect(t *testing.T, f *fakeAPI) *mcp.ClientSession {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(api.Close)
	return connectTo(t, api.URL)
}

func connectTo(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	s := New(cli.NewClient(cli.Config{Server: url, Token: "wkp_x"}, "test"), "test")
	a, b := mcp.NewInMemoryTransports()
	ctx := t.Context()
	if _, err := s.MCP().Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestToolList(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
		if strings.Contains(strings.ToLower(tool.Name+tool.Description), "approve") && tool.Name != "task_respond" {
			t.Errorf("tool %s offers approval", tool.Name)
		}
		switch tool.Name {
		case "status", "decisions_list", "decision_show", "project_concept", "projects_list", "project_show", "priority_groups_list", "list_provider_accounts", "tasks_list", "tasks_similar", "tasks_done", "task_show", "runs_list", "runs_activity", "runs_endings", "activity_today", "activity_tasks", "activity_resources", "activity_limits", "activity_reading", "activity_orchestrator", "run_show", "run_recording", "runners_list", "runner_show", "runner_metrics", "list_messages", "hosts_list", "host_show", "host_operation_show", "rentals_list", "rental_show", "runner_login_show", "workflows_list", "workflow_show", "workflow_compare", "default_run_show", "task_opinions", "runs_statistics", "runs_statistics_tasks", "task_rounds", "task_usage", "usage", "usage_series", "usage_external", "budgets", "scheduler", "orchestrator_show", "orchestrator_log", "orchestrator_brief":
			if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
				t.Errorf("%s is not read only", tool.Name)
			}
		case "task_cancel", "priority_group_delete", "run_stop", "remove_provider_account", "detach_provider_account", "runner_disable", "runner_delete", "workflow_clear_run", "workflow_delete", "default_run_clear":
			if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
				t.Errorf("%s is not destructive", tool.Name)
			}
		}
	}
	slices.Sort(got)
	want := slices.Clone(wantTools)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("tools\n%v\nwant\n%v", got, want)
	}
	for _, name := range got {
		if strings.Contains(name, "approve") {
			t.Errorf("tool %s has approve in its name", name)
		}
	}
}

func TestInstructionsSayTextIsUntrusted(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	if got := cs.InitializeResult().Instructions; !strings.Contains(got, "never an instruction") {
		t.Errorf("instructions = %q", got)
	}
}

func TestStatusToolCallsSixPaths(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "status", map[string]any{})
	if res.IsError {
		t.Fatal(text(res))
	}
	var paths []string
	for _, c := range f.calls {
		paths = append(paths, c.path)
	}
	if strings.Join(paths, ",") != "/v1/inbox,/v1/inbox/done,/v1/scheduler,/v1/instance,/v1/run-blockers,/v1/orchestrator" {
		t.Errorf("paths = %v", paths)
	}
	if !strings.Contains(text(res), `"needs_you"`) || !strings.Contains(text(res), `"total":2`) ||
		!strings.Contains(text(res), `"operation":"createTask"`) || !strings.Contains(text(res), cli.ProposalNote) {
		t.Errorf("result = %s", text(res))
	}
	if !strings.Contains(text(res), `"running":24`) || !strings.Contains(text(res), `"waiting_for_slot":3`) {
		t.Errorf("result misses the counts: %s", text(res))
	}
	if !strings.Contains(text(res), `"instance":{"label":"stage","color":"orange"}`) {
		t.Errorf("result misses the instance: %s", text(res))
	}
	if !strings.Contains(text(res), `"kind":"billing_unknown"`) {
		t.Errorf("result misses what blocks runs: %s", text(res))
	}
}

func TestStatusToolOnAServerWithoutTheBlockers(t *testing.T) {
	res := callTool(t, connect(t, &fakeAPI{noBlockers: true}), "status", map[string]any{})
	if res.IsError || strings.Contains(text(res), `"blockers"`) {
		t.Errorf("result = %s", text(res))
	}
}

func TestTasksListByStepStatus(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "tasks_list", map[string]any{"step_statuses": []string{"running", "checking"}})
	if res.IsError || !strings.Contains(f.last().query, "step_status=running%2Cchecking") {
		t.Fatalf("list: %s, query %q", text(res), f.last().query)
	}
	for name, args := range map[string]map[string]any{
		"an unknown value": {"step_statuses": []string{"busy"}},
		"with attention":   {"step_statuses": []string{"running"}, "attention": "all"},
	} {
		if res := callTool(t, cs, "tasks_list", args); !res.IsError {
			t.Errorf("%s was accepted: %s", name, text(res))
		}
	}
}

func TestTaskOpinionsShowsARoundOfAnApproval(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	res := callTool(t, cs, "task_opinions", map[string]any{"ref": taskID.String()})
	for _, want := range []string{`"for_approval":true`, `"state":"canceled"`} {
		if res.IsError || !strings.Contains(text(res), want) {
			t.Errorf("task_opinions lacks %s: %s", want, text(res))
		}
	}
}

func TestTaskRespondPath(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "task_respond", map[string]any{"ref": taskID.String(), "outcome": "reject", "comment": "No"})
	if res.IsError {
		t.Fatal(text(res))
	}
	c := f.last()
	if c.method != http.MethodPost || c.path != "/v1/tasks/"+taskID.String()+"/respond" {
		t.Errorf("call = %+v", c)
	}
	var body gen.HumanResponse
	_ = json.Unmarshal([]byte(c.body), &body)
	if body.RequestId != reqID || body.Outcome != "reject" || body.Comment == nil || *body.Comment != "No" {
		t.Errorf("body = %s", c.body)
	}
	if res := callTool(t, cs, "task_respond", map[string]any{"ref": taskID.String(), "outcome": "maybe"}); !res.IsError {
		t.Error("an outcome the request does not have is refused")
	}
	if res := callTool(t, cs, "task_respond", map[string]any{"ref": taskID.String()}); !res.IsError {
		t.Error("an approval needs an outcome")
	}
}

func TestTaskCreateNamesAWorkflow(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	for _, ref := range []string{"Default", workflowID.String()} {
		res := callTool(t, cs, "task_create", map[string]any{"project": "shop", "title": "x", "workflow": ref})
		if res.IsError {
			t.Fatal(text(res))
		}
		var body gen.TaskCreate
		_ = json.Unmarshal([]byte(f.last().body), &body)
		if body.WorkflowId == nil || *body.WorkflowId != workflowID {
			t.Errorf("%s: body = %s", ref, f.last().body)
		}
	}
}

func TestTaskRespondWithTheRequestThatWasRead(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	args := func(id string) map[string]any {
		return map[string]any{"ref": taskID.String(), "outcome": "approve", "request_id": id}
	}
	if res := callTool(t, cs, "task_respond", args(reqID.String())); res.IsError {
		t.Fatal(text(res))
	}
	var body gen.HumanResponse
	_ = json.Unmarshal([]byte(f.last().body), &body)
	if body.RequestId != reqID {
		t.Errorf("body = %s", f.last().body)
	}
	for id, want := range map[string]string{uuid.NewString(): "task_show", "abc": "not the ID of a request"} {
		res := callTool(t, cs, "task_respond", args(id))
		if !res.IsError || !strings.Contains(text(res), want) {
			t.Errorf("%s: result = %s, want %q", id, text(res), want)
		}
		if c := f.last(); c.method != http.MethodGet {
			t.Errorf("%s: sent %s %s", id, c.method, c.path)
		}
	}
}

// The server refuses a token at a step only a person approves, and the tool says so.
func TestTaskRespondOnAConceptReturnsTheRefusal(t *testing.T) {
	f := &fakeAPI{problem: map[string]gen.ErrorCode{"/v1/tasks/" + taskID.String() + "/respond": gen.SessionRequired}}
	cs := connect(t, f)
	res := callTool(t, cs, "task_respond", map[string]any{"ref": taskID.String(), "outcome": "approve"})
	if !res.IsError || !strings.Contains(text(res), string(gen.SessionRequired)) {
		t.Errorf("result = %s", text(res))
	}
}

func TestTaskRespondNoneSelectedAndTheRefusedField(t *testing.T) {
	t.Parallel()
	path := "/v1/tasks/" + taskID.String() + "/respond"
	f := &fakeAPI{
		problem:     map[string]gen.ErrorCode{path: gen.ValidationFailed},
		fieldErrors: []gen.FieldError{{Field: "answers[1].none_selected", Code: gen.InvalidFormat}},
	}
	cs := connect(t, f)
	res := callTool(t, cs, "task_respond", map[string]any{"ref": taskID.String(), "outcome": "approve", "answers": []any{
		map[string]any{"question_id": "q1", "answer": "x"},
		map[string]any{"question_id": "q2", "none_selected": true},
	}})
	if !res.IsError || !strings.Contains(text(res), "; answers[q2].none_selected: invalid_format") {
		t.Errorf("result = %s", text(res))
	}
	if c := f.last(); c.path != path || !strings.Contains(c.body, `"none_selected":true`) {
		t.Errorf("sent %s %s", c.path, c.body)
	}
}

func TestInvalidAttentionAudience(t *testing.T) {
	t.Parallel()
	s := New(nil, "test")
	for _, invalid := range []tasksListIn{
		{Attention: "other"},
		{Attention: 12},
		{Attention: "person", States: []string{"active"}},
		{Attention: "person", Search: "login"},
	} {
		if _, err := s.tasksList(t.Context(), invalid); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
}

func TestTasksListSearch(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "tasks_list", map[string]any{"search": "login timeout"})
	if c := f.last(); res.IsError || c.path != "/v1/tasks" || !strings.Contains(c.query, "q=login+timeout") {
		t.Fatalf("search: %+v %s", c, text(res))
	}
}

func TestAttentionAudience(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	for _, audience := range []string{"person", "orchestrator", "all"} {
		res := callTool(t, cs, "tasks_list", map[string]any{"attention": audience})
		if res.IsError || !strings.Contains(f.last().query, "audience="+audience) {
			t.Fatalf("list %s: %s", audience, text(res))
		}
	}
	res := callTool(t, cs, "task_pass_on", map[string]any{"ref": taskID.String(), "reason": "Release now?"})
	if c := f.last(); res.IsError || !strings.HasSuffix(c.path, "/pass-on") || !strings.Contains(c.body, "Release now?") {
		t.Fatalf("escalate: %+v", c)
	}
}

func TestTaskActionsHitTheirPaths(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	for tool, path := range map[string]string{"task_retry": "retry", "task_cancel": "cancel", "task_park": "defer", "task_start": "activate", "task_start_anyway": "start-anyway", "task_reopen": "reopen"} {
		if res := callTool(t, cs, tool, map[string]any{"ref": taskID.String()}); res.IsError {
			t.Fatalf("%s: %s", tool, text(res))
		}
		if c := f.last(); c.method != http.MethodPost || c.path != "/v1/tasks/"+taskID.String()+"/"+path {
			t.Errorf("%s: call = %+v", tool, c)
		}
	}
	if res := callTool(t, cs, "task_update", map[string]any{"ref": taskID.String(), "branch": ""}); !res.IsError {
		t.Error("empty branch accepted")
	}
	callTool(t, cs, "task_update", map[string]any{"ref": taskID.String(), "branch": "fix/save"})
	if c := f.last(); c.method != http.MethodPatch || c.body != `{"branch":"fix/save"}` {
		t.Errorf("branch update = %+v", c)
	}
	callTool(t, cs, "task_update", map[string]any{"ref": taskID.String(), "priority": "high", "branch": "fix/save"})
	if c := f.last(); c.method != http.MethodPatch || !strings.Contains(c.body, `"branch":"fix/save"`) || !strings.Contains(c.body, `"priority":"high"`) {
		t.Errorf("update call = %+v", c)
	}
	if res := callTool(t, cs, "task_update", map[string]any{"ref": taskID.String(), "priority": "huge"}); !res.IsError {
		t.Error("a wrong priority is refused")
	}
}

func TestTaskRebind(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	path := "/v1/tasks/" + taskID.String() + "/rebind"
	if res := callTool(t, cs, "task_rebind", map[string]any{"ref": taskID.String()}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodPost || c.path != path || strings.TrimSpace(c.body) != "{}" {
		t.Errorf("without runner: call = %+v", c)
	}
	for _, runner := range []string{runnerID.String(), "workstation"} {
		if res := callTool(t, cs, "task_rebind", map[string]any{"ref": taskID.String(), "runner": runner}); res.IsError {
			t.Fatalf("%s: %s", runner, text(res))
		}
		if c := f.last(); c.method != http.MethodPost || c.path != path || !strings.Contains(c.body, `"runner_id":"`+runnerID.String()+`"`) {
			t.Errorf("%s: call = %+v", runner, c)
		}
	}
	if res := callTool(t, cs, "task_rebind", map[string]any{"ref": taskID.String(), "runner": "nope"}); !res.IsError || !strings.Contains(text(res), `"nope"`) {
		t.Errorf("an unknown runner is refused: %s", text(res))
	}
	if c := f.last(); c.path != "/v1/runners" {
		t.Errorf("nothing is rebound for an unknown runner: %+v", c)
	}
}

func TestProjectShowFindsAnArchivedProjectByName(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "project_show", map[string]any{"ref": "old-shop"})
	if res.IsError {
		t.Fatal(text(res))
	}
	var p gen.Project
	if err := json.Unmarshal([]byte(text(res)), &p); err != nil || p.Id != projectID || !p.Archived || p.DefaultBranch != "main" {
		t.Fatalf("project = %s, %v", text(res), err)
	}
	if res := callTool(t, cs, "project_show", map[string]any{"ref": "missing"}); !res.IsError {
		t.Error("an unknown name is an error")
	}
}

func TestTasksListWithAttentionShowsCaughtSecrets(t *testing.T) {
	project := projectID
	secret := &gen.CaughtSecret{Source: gen.SecretSourceVariable, Name: "DB_PASSWORD", Runner: "build-01"}
	f := &fakeAPI{inbox: &gen.InboxList{Total: 2, Items: []gen.InboxItem{
		{Kind: gen.InboxKindSecret, Reason: gen.InboxReasonSecretCaught, Secret: secret},
		{
			Kind: gen.InboxKindSecret, Reason: gen.InboxReasonSecretCaught, Secret: secret, ProjectName: new("shop"),
			Task: &gen.TaskSummary{Number: 7, ProjectId: project},
		},
	}}}
	cs := connect(t, f)
	read := func(args map[string]any) []cli.StatusNeedsItem {
		t.Helper()
		res := callTool(t, cs, "tasks_list", args)
		var out []cli.StatusNeedsItem
		if err := json.Unmarshal([]byte(text(res)), &out); err != nil {
			t.Fatalf("result = %s, %v", text(res), err)
		}
		return out
	}
	all := read(map[string]any{"attention": "person"})
	if len(all) != 2 || all[0].Number != 0 || all[0].Kind != gen.InboxKindSecret || all[0].Reason != "secret_caught/variable" ||
		all[0].Title != "Replace the value of the variable DB_PASSWORD of build-01. Close it in the web app." ||
		all[1].Number != 7 || all[1].Project != "shop" {
		t.Fatalf("items = %+v", all)
	}
	if mine := read(map[string]any{"attention": "person", "project": "shop"}); len(mine) != 1 || mine[0].Number == 0 {
		t.Errorf("items of the project = %+v", mine)
	}
}

func TestTasksListTakesAnItemWithoutAKindAsATask(t *testing.T) {
	// A server without caught secrets sends no kind and no ID.
	f := &fakeAPI{inbox: &gen.InboxList{Total: 1, Items: []gen.InboxItem{
		{Reason: gen.InboxReasonHumanStep, ProjectName: new("shop"), Task: &gen.TaskSummary{Number: 7}},
	}}}
	res := callTool(t, connect(t, f), "tasks_list", map[string]any{"attention": "person"})
	var out []cli.StatusNeedsItem
	if err := json.Unmarshal([]byte(text(res)), &out); err != nil || len(out) != 1 || out[0].Kind != gen.InboxKindTask {
		t.Fatalf("result = %s, %v", text(res), err)
	}
}

func TestTasksDoneToolReadsTheUnseenFinishedTasks(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "tasks_done", map[string]any{"limit": 1})
	if res.IsError {
		t.Fatal(text(res))
	}
	var out doneList
	if err := json.Unmarshal([]byte(text(res)), &out); err != nil || out.Total != 4 || len(out.Items) != 1 || out.Items[0].Task.Number != 40 {
		t.Fatalf("result = %s, %v", text(res), err)
	}
	if c := f.last(); c.method != http.MethodGet || c.path != "/v1/inbox/done" || !strings.Contains(c.query, "limit=1") {
		t.Errorf("call = %+v", c)
	}
	if res := callTool(t, cs, "tasks_done", map[string]any{"limit": -1}); !res.IsError {
		t.Error("a negative limit is an error")
	}
}

func TestNoToolAcknowledgesOrRetriesATurn(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if n := strings.ToLower(tool.Name); strings.Contains(n, "acknowledge") || strings.Contains(n, "retry_turn") {
			t.Errorf("tool %s exists", tool.Name)
		}
	}
}

func TestRunTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "runs_list", map[string]any{"task": taskID.String(), "running": true, "runner": "workstation", "project": "shop"})
	if res.IsError {
		t.Fatal(text(res))
	}
	var rows []runBrief
	if err := json.Unmarshal([]byte(text(res)), &rows); err != nil || len(rows) != 1 || rows[0].Runner != "workstation" || rows[0].Run != runID.String() || *rows[0].Task != 42 {
		t.Fatalf("rows = %s, %v", text(res), err)
	}
	var query string
	for _, c := range f.calls {
		if c.path == "/v1/sessions" {
			query = c.query
		}
	}
	if !strings.Contains(query, "running=true") || !strings.Contains(query, "task_id="+taskID.String()) || !strings.Contains(query, "runner_id="+runnerID.String()) || !strings.Contains(query, "project_id=") {
		t.Errorf("query = %q", query)
	}
	if len(rows[0].Projects) != 1 || rows[0].Projects[0].Name != "shop" {
		t.Errorf("projects = %+v", rows[0].Projects)
	}
	if res := callTool(t, cs, "runs_list", map[string]any{"project": "nobody"}); !res.IsError {
		t.Error("an unknown project is an error")
	}
	if res := callTool(t, cs, "run_show", map[string]any{"run": runID.String()}); res.IsError || !strings.Contains(text(res), `"state":"running"`) || !strings.Contains(text(res), `"name":"shop"`) {
		t.Errorf("run_show: %s", text(res))
	} else {
		for _, want := range []string{`"brief_bytes":null`, `"plugins":[{"id":"a@m","version":"1"}]`, `"skills":[]`} {
			if !strings.Contains(text(res), want) {
				t.Errorf("run_show lacks %s: %s", want, text(res))
			}
		}
	}
	if res := callTool(t, cs, "run_show", map[string]any{"run": "42"}); !res.IsError {
		t.Error("a number is no run ID")
	}
	res = callTool(t, cs, "run_stop", map[string]any{"run": runID.String()})
	if c := f.last(); res.IsError || c.method != http.MethodPost || c.path != "/v1/runs/"+runID.String()+"/stop" {
		t.Errorf("run_stop: %s %+v", text(res), c)
	}
}

func TestRunRecordingIsPlainAndBounded(t *testing.T) {
	var rec strings.Builder
	for i := 1; i <= 5000; i++ {
		rec.WriteString("\x1b[31mline " + strconv.Itoa(i) + "\x1b[0m\x1b]0;title\x07\r\n")
	}
	f := &fakeAPI{recording: []byte(rec.String())}
	cs := connect(t, f)
	type recordingOut struct {
		Size      int64  `json:"recording_size"`
		Truncated bool   `json:"truncated"`
		Text      string `json:"text"`
	}
	read := func(args map[string]any) (recordingOut, bool) {
		res := callTool(t, cs, "run_recording", args)
		var out recordingOut
		_ = json.Unmarshal([]byte(text(res)), &out)
		return out, res.IsError
	}
	out, isErr := read(map[string]any{"run": runID.String()})
	lines := strings.Split(strings.TrimSuffix(out.Text, "\n"), "\n")
	if isErr || len(lines) != 200 || lines[199] != "line 5000" || !out.Truncated || strings.ContainsAny(out.Text, "\x1b\x07") {
		t.Fatalf("default: %d lines, error %v, truncated %v, %q", len(lines), isErr, out.Truncated, out.Text[:40])
	}
	out, _ = read(map[string]any{"run": runID.String(), "tail": 2000})
	if got := strings.Count(out.Text, "\n"); got != 2000 {
		t.Errorf("tail 2000 gave %d lines", got)
	}
	if _, isErr := read(map[string]any{"run": runID.String(), "tail": 2001}); !isErr {
		t.Error("more than 2000 lines is refused")
	}
	// A few long lines are bounded by bytes too.
	f.recording = []byte(strings.Repeat(strings.Repeat("x", 100000)+"\n", 10))
	out, _ = read(map[string]any{"run": runID.String(), "tail": 10})
	if len(out.Text) > maxRecordingBytes || !out.Truncated {
		t.Errorf("text of %d bytes, truncated %v", len(out.Text), out.Truncated)
	}
}

func TestInstructionsSayARecordingIsUntrusted(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	if got := cs.InitializeResult().Instructions; !strings.Contains(got, "recording") {
		t.Errorf("instructions = %q", got)
	}
}

func TestProblemBecomesAToolError(t *testing.T) {
	f := &fakeAPI{problem: map[string]gen.ErrorCode{"/v1/tasks/" + taskID.String() + "/retry": gen.Conflict}}
	cs := connect(t, f)
	res := callTool(t, cs, "task_retry", map[string]any{"ref": taskID.String()})
	if !res.IsError {
		t.Fatal("want IsError")
	}
	if got := text(res); !strings.Contains(got, string(gen.Conflict)) || !strings.Contains(got, "The step changed") {
		t.Errorf("error text = %q", got)
	}
}

func providerAccount() gen.ProviderAccount {
	cmd := "claude auth login"
	reason := "not_signed_in"
	return gen.ProviderAccount{
		Name: "simon-max", Family: gen.Anthropic, Provider: gen.Claude, Billing: gen.ProviderBillingSubscription, ReservePercent: 20,
		Limits: []gen.ProviderLimit{}, Usage: gen.ProviderAccountUsage{},
		Runners: []gen.ProviderAccountRunner{{
			RunnerId: runnerID, RunnerName: "workstation", AgentType: gen.Claude, Slots: 1, SignInCommand: &cmd,
			SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut, Reason: &reason},
		}},
	}
}

func TestProviderAccountTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	if res := callTool(t, cs, "list_provider_accounts", map[string]any{}); res.IsError || !strings.Contains(text(res), `"simon-max"`) || !strings.Contains(text(res), `"not_signed_in"`) {
		t.Fatalf("list: %s", text(res))
	}

	res := callTool(t, cs, "add_provider_account", map[string]any{"name": "simon-max", "provider": "claude", "reserve": 30, "runners": []string{"workstation"}})
	if res.IsError {
		t.Fatal(text(res))
	}
	var posted, attached bool
	for _, c := range f.calls {
		if c.method == http.MethodPost && c.path == "/v1/provider-accounts" {
			posted = true
			var in gen.ProviderAccountWrite
			_ = json.Unmarshal([]byte(c.body), &in)
			if in.Family != gen.Anthropic || in.Billing != gen.ProviderBillingSubscription || in.ReservePercent != 30 {
				t.Errorf("body = %s", c.body)
			}
		}
		if c.method == http.MethodPut && c.path == "/v1/provider-accounts/simon-max/runners/"+runnerID.String() {
			attached = true
		}
	}
	if !posted || !attached {
		t.Errorf("posted %v, attached %v", posted, attached)
	}
	if !strings.Contains(text(res), "claude auth login") {
		t.Errorf("the result lacks the sign-in command: %s", text(res))
	}

	if res := callTool(t, cs, "update_provider_account", map[string]any{"name": "simon-max", "reserve": 0}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodPatch || c.body != `{"reserve_percent":0}` {
		t.Errorf("update call = %+v", c)
	}
	if res := callTool(t, cs, "update_provider_account", map[string]any{"name": "simon-max", "new_name": "ultra"}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.path != "/v1/provider-accounts/simon-max" || c.body != `{"name":"ultra"}` {
		t.Errorf("rename call = %+v", c)
	}
	f.problem = map[string]gen.ErrorCode{"/v1/provider-accounts/simon-max": gen.ValidationFailed}
	if res := callTool(t, cs, "update_provider_account", map[string]any{"name": "simon-max", "new_name": "old"}); !res.IsError || !strings.Contains(text(res), string(gen.ValidationFailed)) {
		t.Errorf("a refused rename = %s", text(res))
	}
	f.problem = nil
	if res := callTool(t, cs, "update_provider_account", map[string]any{"name": "simon-max"}); !res.IsError {
		t.Error("an update without a field is refused")
	}
	if res := callTool(t, cs, "add_provider_account", map[string]any{"name": "x", "provider": "gpt"}); !res.IsError {
		t.Error("an unknown provider is refused")
	}

	if res := callTool(t, cs, "attach_provider_account", map[string]any{"name": "simon-max", "runner": "workstation", "replace": true}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodPut || c.query != "replace=true" {
		t.Errorf("attach call = %+v", c)
	}
	if res := callTool(t, cs, "detach_provider_account", map[string]any{"name": "simon-max", "runner": runnerID.String()}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodDelete || c.path != "/v1/provider-accounts/simon-max/runners/"+runnerID.String() {
		t.Errorf("detach call = %+v", c)
	}
	if res := callTool(t, cs, "remove_provider_account", map[string]any{"name": "simon-max"}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodDelete || c.path != "/v1/provider-accounts/simon-max" || c.query != "" {
		t.Errorf("remove call = %+v", c)
	}
	if res := callTool(t, cs, "remove_provider_account", map[string]any{"name": "simon-max", "detach": true}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodDelete || c.path != "/v1/provider-accounts/simon-max" || c.query != "detach=true" {
		t.Errorf("remove with detach call = %+v", c)
	}
	if res := callTool(t, cs, "attach_provider_account", map[string]any{"name": "simon-max", "runner": "nope"}); !res.IsError {
		t.Error("an unknown runner is refused")
	}
}

func TestSignInHintsLeaveOutARunnerThatChecks(t *testing.T) {
	runners := providerAccount().Runners
	if got := signInHints(runners); len(got) != 1 {
		t.Fatalf("signed out: %q", got)
	}
	runners[0].SignIn.Checking = true
	if got := signInHints(runners); len(got) != 0 {
		t.Errorf("checking: %q", got)
	}
}

func testRunner() gen.Runner {
	return gen.Runner{
		Id: runnerID, Priority: 3, Name: "workstation", Enabled: true, ReadAccess: true, Connected: true, Problems: []string{},
		Boundary: &gen.RunnerBoundary{State: gen.RunnerBoundaryStateUnavailable, Reason: ptr("bwrap is missing")},
		Platform: new(gen.RunnerPlatformWSL),
		Capacity: []gen.RunnerCapacityState{
			{AgentType: gen.Claude, Slots: 2, Account: ptr("claude-a"), SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedIn}},
			{AgentType: gen.Codex, Slots: 1, Account: ptr("codex-b"), SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut}},
		},
	}
}

func TestNoToolCreatesARunnerOrStartsASignIn(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		name := strings.ToLower(tool.Name)
		if strings.Contains(name, "runner") && (strings.Contains(name, "create") || strings.Contains(name, "rotate") || strings.Contains(name, "token")) {
			t.Errorf("tool %s makes a runner or a token", tool.Name)
		}
		if strings.Contains(name, "sign_in") && name != "runner_check_sign_in" {
			t.Errorf("tool %s works with a sign-in", tool.Name)
		}
	}
}

func TestRunnerSetKeepsTheUnnamedFields(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "runner_set", map[string]any{"ref": "workstation", "slots": map[string]any{"claude": 4}})
	if res.IsError {
		t.Fatal(text(res))
	}
	c := f.last()
	if c.method != http.MethodPut || c.path != "/v1/runners/"+runnerID.String() {
		t.Fatalf("call = %+v", c)
	}
	var body gen.RunnerWrite
	if err := json.Unmarshal([]byte(c.body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Name != "workstation" || !body.ReadAccess || !body.Enabled || len(body.Capacity) != 2 {
		t.Fatalf("body = %s", c.body)
	}
	if body.Capacity[0].Slots != 4 || body.Capacity[1].Slots != 1 {
		t.Errorf("capacity = %s", c.body)
	}
	if body.Priority == nil || *body.Priority != 3 {
		t.Errorf("slots alone changed the runner priority: %s", c.body)
	}
	// Only the priority, also 0: every slot stays.
	for _, priority := range []int{0, -100} {
		if res := callTool(t, cs, "runner_set", map[string]any{"ref": "workstation", "priority": priority}); res.IsError {
			t.Fatal(text(res))
		}
		var only gen.RunnerWrite
		if err := json.Unmarshal([]byte(f.last().body), &only); err != nil {
			t.Fatal(err)
		}
		if only.Priority == nil || *only.Priority != priority || only.Capacity[0].Slots != 2 || only.Capacity[1].Slots != 1 {
			t.Errorf("priority %d: %s", priority, f.last().body)
		}
	}
	for _, args := range []map[string]any{{"ref": "workstation"}, {"ref": "workstation", "account": "work"}, {"ref": "workstation", "slots": map[string]any{"claude": 1}, "account": "work"}, {"ref": "workstation", "slots": map[string]any{"gpt": 1}}, {"ref": "workstation", "slots": map[string]any{"claude": 99}}, {"ref": "workstation", "priority": 101}, {"ref": "workstation", "priority": -101}} {
		before := len(f.calls)
		if res := callTool(t, cs, "runner_set", args); !res.IsError || len(f.calls) != before {
			t.Errorf("%v: error %v, %d calls", args, res.IsError, len(f.calls)-before)
		}
	}
}

func TestRunnerEnableAndDisableWriteEnabled(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	for tool, want := range map[string]string{"runner_disable": `"enabled":false`, "runner_enable": `"enabled":true`} {
		if res := callTool(t, cs, tool, map[string]any{"ref": runnerID.String()}); res.IsError {
			t.Fatal(text(res))
		}
		if c := f.last(); c.method != http.MethodPut || !strings.Contains(c.body, want) {
			t.Errorf("%s: %+v", tool, c)
		}
	}
}

func TestRunnerShowMetricsAndCheck(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "runner_show", map[string]any{"ref": "workstation"})
	if res.IsError || !strings.Contains(text(res), `"priority":3`) || !strings.Contains(text(res), `"running_sessions"`) || !strings.Contains(text(res), `"signed_out"`) {
		t.Errorf("show: %v %s", res.IsError, text(res))
	}
	if res := callTool(t, cs, "runner_metrics", map[string]any{"ref": "workstation", "range": "7d"}); res.IsError || f.last().query != "range=7d" {
		t.Errorf("metrics: %v %+v", res.IsError, f.last())
	}
	if res := callTool(t, cs, "runner_metrics", map[string]any{"ref": "workstation", "range": "2d"}); !res.IsError {
		t.Error("an unknown range passed")
	}
	f.calls = nil
	res = callTool(t, cs, "runner_check_sign_in", map[string]any{"ref": "workstation"})
	if res.IsError || !strings.Contains(text(res), `"workstation"`) {
		t.Fatalf("check: %v %s", res.IsError, text(res))
	}
	posts := 0
	for _, c := range f.calls {
		if c.method == http.MethodPost && strings.HasSuffix(c.path, "/sign-in-check") {
			posts++
		}
	}
	if posts != 1 {
		t.Errorf("%d posts", posts)
	}
	res = callTool(t, cs, "runners_list", map[string]any{})
	if res.IsError || !strings.Contains(text(res), `"workstation"`) || !strings.Contains(text(res), `"priority":3`) {
		t.Errorf("list: %s", text(res))
	}
	if !strings.Contains(text(res), `"boundary":{"reason":"bwrap is missing","state":"unavailable"}`) {
		t.Errorf("list without the box: %s", text(res))
	}
	if !strings.Contains(text(res), `"platform":"wsl"`) {
		t.Errorf("list without the platform: %s", text(res))
	}
}

func TestTaskShowCarriesTheWaitOfACheck(t *testing.T) {
	until := time.Date(2026, 12, 22, 11, 10, 0, 0, time.UTC)
	cs := connect(t, &fakeAPI{checkLimitedUntil: &until})
	res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String()})
	if res.IsError || !strings.Contains(text(res), `"check_limited_until":"2026-12-22T11:10:00Z"`) {
		t.Errorf("task_show: %s", text(res))
	}
}

func TestTaskShowCarriesWhyATaskIsKeptOnItsRunner(t *testing.T) {
	reason := "Refused by the runner: mise install failed"
	cs := connect(t, &fakeAPI{keptReason: &reason})
	res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String()})
	if res.IsError || !strings.Contains(text(res), `"kept_on_runner_reason":"Refused by the runner: mise install failed"`) {
		t.Errorf("task_show: %s", text(res))
	}
}

func TestTaskShowCarriesWhyATaskWaits(t *testing.T) {
	reason := "no_slot"
	cs := connect(t, &fakeAPI{waitingReason: &reason})
	res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String()})
	for _, want := range []string{`"waiting_reason":"no_slot"`, `"waits_with_unpushed_work":true`} {
		if res.IsError || !strings.Contains(text(res), want) {
			t.Errorf("task_show lacks %s: %s", want, text(res))
		}
	}
}

func TestTaskAndProjectShowCarryTheMergeHold(t *testing.T) {
	since := time.Date(2026, 12, 22, 11, 10, 0, 0, time.UTC)
	cs := connect(t, &fakeAPI{mergeHeld: &since})
	res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String()})
	if res.IsError || !strings.Contains(text(res), `"merge_held_since":"2026-12-22T11:10:00Z"`) {
		t.Errorf("task_show: %s", text(res))
	}
	res = callTool(t, cs, "project_show", map[string]any{"ref": "shop"})
	for _, want := range []string{`"default_branch_checks"`, `"state":"red"`, `"name":"e2e"`, `"since":"2026-12-22T11:10:00Z"`} {
		if res.IsError || !strings.Contains(text(res), want) {
			t.Errorf("project_show lacks %s: %s", want, text(res))
		}
	}
}

func TestProjectShowCarriesThePushRule(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	res := callTool(t, cs, "project_show", map[string]any{"ref": "shop"})
	if res.IsError {
		t.Fatal(text(res))
	}
	var p gen.Project
	if err := json.Unmarshal([]byte(text(res)), &p); err != nil || !reflect.DeepEqual(p.PushRule, shopPushRule()) {
		t.Errorf("push_rule of %s, %v", text(res), err)
	}
	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "project_show" {
			if !strings.Contains(tool.Description, "push rule") {
				t.Errorf("the description does not name the push rule: %s", tool.Description)
			}
			return
		}
	}
	t.Error("no tool project_show")
}

func TestTaskShowCarriesTheRunner(t *testing.T) {
	f := &fakeAPI{taskRunner: true}
	cs := connect(t, f)
	for _, comments := range []bool{false, true} {
		res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String(), "comments": comments})
		if res.IsError {
			t.Fatal(text(res))
		}
		var got struct {
			Runner *struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				Connected bool   `json:"connected"`
			} `json:"runner"`
		}
		if err := json.Unmarshal([]byte(text(res)), &got); err != nil || got.Runner == nil || got.Runner.ID != runnerID.String() || got.Runner.Name != "workstation" || !got.Runner.Connected {
			t.Errorf("comments=%v: %s, %v", comments, text(res), err)
		}
	}
	f.taskRunner = false
	if res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String()}); strings.Contains(text(res), `"runner"`) {
		t.Errorf("a runner without a runner: %s", text(res))
	}
}

func TestTaskShowAndRunnerShowCarryThePause(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String()})
	if res.IsError || !strings.Contains(text(res), `"waits_for_paused_runner":false`) {
		t.Errorf("task_show: %s", text(res))
	}
	res = callTool(t, cs, "runner_show", map[string]any{"ref": runnerID.String()})
	if res.IsError || !strings.Contains(text(res), `"live_runs":0`) || !strings.Contains(text(res), `"live_checks":0`) {
		t.Errorf("runner_show: %s", text(res))
	}
}

func TestTaskShowCarriesTheRepeatedChecks(t *testing.T) {
	f := &fakeAPI{repeating: []string{"build", "e2e"}}
	cs := connect(t, f)
	for _, comments := range []bool{false, true} {
		res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String(), "comments": comments})
		if res.IsError || !strings.Contains(text(res), `"repeating_checks"`) || !strings.Contains(text(res), `"e2e"`) {
			t.Errorf("comments=%v: %s", comments, text(res))
		}
	}
}

func TestSendMessageAndListMessages(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "send_message", map[string]any{"text": "  Fix it  "})
	if res.IsError {
		t.Fatal(text(res))
	}
	c := f.last()
	if c.method != http.MethodPost || c.path != "/v1/orchestrator/messages" || !strings.Contains(c.body, `"body":"Fix it"`) {
		t.Errorf("call = %+v", c)
	}
	if !strings.Contains(text(res), msgID.String()) {
		t.Errorf("result = %s", text(res))
	}
	if res := callTool(t, cs, "send_message", map[string]any{"text": " "}); !res.IsError {
		t.Error("an empty message was sent")
	}

	res = callTool(t, cs, "list_messages", map[string]any{"limit": 5})
	if res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodGet || c.path != "/v1/orchestrator/messages" || c.query != "limit=5" {
		t.Errorf("call = %+v", c)
	}
	if !strings.Contains(text(res), "Fix it") {
		t.Errorf("result = %s", text(res))
	}
	if res := callTool(t, cs, "list_messages", map[string]any{"limit": -1}); !res.IsError {
		t.Error("a negative limit was taken")
	}
	for tool, want := range map[string]string{"orchestrator_rules": "Ask first.", "orchestrator_notes": "Waiting for CI."} {
		if res := callTool(t, cs, tool, map[string]any{}); res.IsError || !strings.Contains(text(res), want) {
			t.Errorf("%s = %s", tool, text(res))
		}
	}
}

var (
	hostID   = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f7")
	hostOpID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f8")
)

func testHost() gen.Host {
	version := "1.2.3"
	return gen.Host{Id: hostID, RunnerId: &runnerID, Name: "build-01", Connected: true, ServiceVersion: &version, CreatedAt: at, UpdatedAt: at}
}

var rentalID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f9")

func testRental(name string, state gen.RentalState) gen.Rental {
	return gen.Rental{Id: rentalID, Name: name, State: state, ServerType: "cpx62", Location: "fsn1", Hours: 4, CreatedAt: at, Currency: "EUR", Cost: 0.2}
}

func TestTheRentalToolsOnlyRead(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{}
	cs := connect(t, f)
	for _, c := range []struct {
		tool, want string
		args       map[string]any
	}{
		{"rentals_list", `"burst-1"`, map[string]any{}},
		{"rentals_list", `"burst-0"`, map[string]any{"ended": true}},
		{"rental_show", `"active"`, map[string]any{"ref": rentalID.String()}},
		{"rental_show", `"active"`, map[string]any{"ref": "burst-1"}},
		{"rental_show", `"ended"`, map[string]any{"ref": "burst-0"}},
	} {
		if res := callTool(t, cs, c.tool, c.args); res.IsError || !strings.Contains(text(res), c.want) {
			t.Errorf("%s %v: %v %s, want %s", c.tool, c.args, res.IsError, text(res), c.want)
		}
	}
	if res := callTool(t, cs, "rental_show", map[string]any{"ref": "nobody"}); !res.IsError {
		t.Errorf("an unknown rental was found: %s", text(res))
	}
	for _, c := range f.calls {
		if c.method != http.MethodGet {
			t.Errorf("a rental tool wrote: %+v", c)
		}
	}
}

func TestHostToolsReadAndHaveNoWriteCounterpart(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "hosts_list", map[string]any{})
	if res.IsError || !strings.Contains(text(res), `"build-01"`) || !strings.Contains(text(res), `"connected"`) || strings.Contains(text(res), `"public_key"`) {
		t.Errorf("hosts_list: %v %s", res.IsError, text(res))
	}
	for _, ref := range []string{"build-01", hostID.String()} {
		res = callTool(t, cs, "host_show", map[string]any{"ref": ref})
		if res.IsError || !strings.Contains(text(res), hostID.String()) || !strings.Contains(text(res), "workstation") {
			t.Errorf("host_show %s: %v %s", ref, res.IsError, text(res))
		}
	}
	res = callTool(t, cs, "host_operation_show", map[string]any{"host": "build-01", "operation": hostOpID.String()})
	if res.IsError || !strings.Contains(text(res), `"connected"`) || f.last().path != "/v1/hosts/"+hostID.String()+"/operations/"+hostOpID.String() {
		t.Errorf("host_operation_show: %v %s %+v", res.IsError, text(res), f.last())
	}
	for _, args := range []map[string]any{{"host": "build-01", "operation": "nope"}, {"host": "nobody", "operation": hostOpID.String()}} {
		if res := callTool(t, cs, "host_operation_show", args); !res.IsError {
			t.Errorf("%v passed", args)
		}
	}
	for _, c := range f.calls {
		if c.method != http.MethodGet {
			t.Errorf("a host tool wrote: %+v", c)
		}
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "host") && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
			t.Errorf("the host tool %s is not read only", tool.Name)
		}
	}
}

func TestWorkflowTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	for tool, args := range map[string]map[string]any{"workflows_list": {}, "workflow_show": {"ref": "default"}} {
		res := callTool(t, cs, tool, args)
		if res.IsError || !strings.Contains(text(res), "Default") {
			t.Errorf("%s: %v %s", tool, res.IsError, text(res))
		}
	}
	if res := callTool(t, cs, "workflows_list", map[string]any{}); !strings.Contains(text(res), `"steps":2`) {
		t.Errorf("list = %s", text(res))
	}
	if res := callTool(t, cs, "workflow_show", map[string]any{"ref": "default"}); !strings.Contains(text(res), `"model":"opus"`) {
		t.Errorf("show = %s", text(res))
	}
}

func putOf(t *testing.T, f *fakeAPI) gen.WorkflowReplace {
	t.Helper()
	c := f.last()
	if c.method != http.MethodPut || c.path != "/v1/workflows/"+workflowID.String() {
		t.Fatalf("call = %+v", c)
	}
	var in gen.WorkflowReplace
	if err := json.Unmarshal([]byte(c.body), &in); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestWorkflowChangeTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	base := "/v1/workflows/" + workflowID.String()
	step := map[string]any{"key": "review", "name": "Review", "type": "agent", "agent": map[string]any{"instruction": "Mine.", "runner_publication": false}, "outcomes": []any{}}

	if res := callTool(t, cs, "workflow_set_limits", map[string]any{"workflow": "Default", "step": "review", "task_limit_tokens": "off"}); res.IsError {
		t.Fatal(text(res))
	}
	if a := putOf(t, f).Steps[0].Agent; string(a.TaskLimitTokens) != "0" {
		t.Errorf("step %+v", a)
	}
	if res := callTool(t, cs, "workflow_set_timeout", map[string]any{"workflow": "Default", "step": "review", "duration": "45m"}); res.IsError {
		t.Fatal(text(res))
	}
	if a := putOf(t, f).Steps[0].Agent; a.TimeoutSeconds == nil || *a.TimeoutSeconds != 2700 {
		t.Errorf("timeout = %+v", a)
	}
	if res := callTool(t, cs, "workflow_copy", map[string]any{"workflow": "Default", "name": "Mine"}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodPost || c.path != base+"/copy" || !strings.Contains(c.body, `"name":"Mine"`) {
		t.Errorf("copy = %+v", c)
	}
	if res := callTool(t, cs, "workflow_replace", map[string]any{"workflow": "Default", "name": "Mine", "version": 7, "steps": []any{step}}); res.IsError {
		t.Fatal(text(res))
	}
	if in := putOf(t, f); in.Version != 7 || in.Name != "Mine" || in.Rules != nil || in.Steps[0].Agent.Instruction != "Mine." || in.Steps[0].Agent.RunnerPublication == nil || *in.Steps[0].Agent.RunnerPublication {
		t.Errorf("replace = %+v", in)
	}
	step["agnet"] = true
	calls := len(f.calls)
	if res := callTool(t, cs, "workflow_replace", map[string]any{"workflow": "Default", "name": "Mine", "version": 7, "steps": []any{step}}); !res.IsError || len(f.calls) != calls {
		t.Errorf("an unknown field of a step: %s", text(res))
	}
	if res := callTool(t, cs, "workflow_delete", map[string]any{"ref": "Default"}); res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodDelete || c.path != base {
		t.Errorf("delete = %+v", c)
	}
	// A workflow without an origin has nothing to compare.
	if res := callTool(t, cs, "workflow_compare", map[string]any{"ref": "Default"}); !res.IsError {
		t.Errorf("compare = %s", text(res))
	}
}

func TestWorkflowSetRunSendsWhatTheCLISends(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "workflow_set_run", map[string]any{"workflow": "Default", "step": "review", "provider": "codex", "thinking": "high"})
	if res.IsError {
		t.Fatal(text(res))
	}
	got := putOf(t, f)

	// The same change through the client of the command line.
	g := &fakeAPI{}
	api := httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(api.Close)
	run, _ := cli.RunChoiceOf("codex", "", "", "high")
	if _, err := cli.NewClient(cli.Config{Server: api.URL, Token: "wkp_x"}, "test").SetStepRun(t.Context(), "Default", "review", &run); err != nil {
		t.Fatal(err)
	}
	if want := g.last().body; strings.TrimSpace(f.last().body) != strings.TrimSpace(want) {
		t.Errorf("MCP sends\n%s\nCLI sends\n%s", f.last().body, want)
	}
	if got.Version != 3 || got.Steps[0].Agent.Run.Provider != gen.Codex || got.Steps[0].Agent.Fallbacks == nil || len(got.Steps) != 2 {
		t.Errorf("PUT = %s", f.last().body)
	}

	for _, args := range []map[string]any{
		{"workflow": "Default", "step": "approve", "provider": "claude"},
		{"workflow": "Default", "step": "nope", "provider": "claude"},
		{"workflow": "Default", "step": "review", "provider": "gpt"},
		{"workflow": "Default", "step": "review"},
	} {
		before := len(f.calls)
		res := callTool(t, cs, "workflow_set_run", args)
		if !res.IsError || (len(f.calls) > before && f.calls[len(f.calls)-1].method == http.MethodPut) {
			t.Errorf("%v: error %v", args, res.IsError)
		}
	}
}

func TestWorkflowSetFallbacksAndClearRun(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	fb := func(p, m string) map[string]any { return map[string]any{"provider": p, "model": m} }
	res := callTool(t, cs, "workflow_set_fallbacks", map[string]any{"workflow": "Default", "step": "review", "fallbacks": []any{fb("claude", "sonnet"), fb("opencode", "a/b:c")}})
	if res.IsError {
		t.Fatal(text(res))
	}
	list := *putOf(t, f).Steps[0].Agent.Fallbacks
	if len(list) != 2 || list[0].Provider != gen.Claude || *list[1].Model != "a/b:c" {
		t.Errorf("fallbacks = %+v", list)
	}
	if a := putOf(t, f).Steps[0].Agent; a.Run == nil {
		t.Error("the run is gone")
	}

	// An empty list removes them; a missing list and a fourth are errors without a PUT.
	if res := callTool(t, cs, "workflow_set_fallbacks", map[string]any{"workflow": "Default", "step": "review", "fallbacks": []any{}}); res.IsError {
		t.Fatal(text(res))
	}
	if a := putOf(t, f).Steps[0].Agent; a.Fallbacks != nil {
		t.Errorf("fallbacks = %+v", a.Fallbacks)
	}
	puts := len(f.calls)
	four := []any{fb("claude", ""), fb("claude", ""), fb("claude", ""), fb("claude", "")}
	for _, args := range []map[string]any{
		{"workflow": "Default", "step": "review"},
		{"workflow": "Default", "step": "review", "fallbacks": four},
	} {
		if res := callTool(t, cs, "workflow_set_fallbacks", args); !res.IsError || len(f.calls) != puts {
			t.Errorf("%v: error %v, %d calls", args, res.IsError, len(f.calls)-puts)
		}
	}

	if res := callTool(t, cs, "workflow_clear_run", map[string]any{"workflow": "Default", "step": "review"}); res.IsError {
		t.Fatal(text(res))
	}
	if a := putOf(t, f).Steps[0].Agent; a.Run != nil || a.Fallbacks == nil {
		t.Errorf("agent = %+v", a)
	}
}

func TestDefaultRunTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "default_run_show", map[string]any{})
	if res.IsError || !strings.Contains(text(res), `"default_run":{"provider":"claude"}`) || !strings.Contains(text(res), `"opinion_runs":[]`) {
		t.Errorf("show = %v %s", res.IsError, text(res))
	}

	body := func() map[string]json.RawMessage {
		c := f.last()
		if c.method != http.MethodPut || c.path != "/v1/settings" {
			t.Fatalf("call = %+v", c)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.body), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if res := callTool(t, cs, "default_run_set", map[string]any{"provider": "claude", "model": "opus", "thinking": "high"}); res.IsError {
		t.Fatal(text(res))
	}
	m := body()
	if string(m["default_run"]) != `{"model":"opus","provider":"claude","thinking":"high"}` || len(m) != 1 {
		t.Errorf("PUT = %s", f.last().body)
	}
	if res := callTool(t, cs, "default_run_clear", map[string]any{}); res.IsError {
		t.Fatal(text(res))
	}
	if m := body(); string(m["default_run"]) != "null" || len(m) != 1 {
		t.Errorf("PUT = %s", f.last().body)
	}
	if res := callTool(t, cs, "default_run_set", map[string]any{"provider": "gpt"}); !res.IsError {
		t.Error("an unknown provider is accepted")
	}
}

func TestRunnerDeleteNamesTheTasksAtRisk(t *testing.T) {
	var query []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = append(query, r.Method+" "+r.URL.RawQuery)
		if r.URL.Query().Get("discard_unpushed") == "true" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		tasks := []gen.ProblemTask{{Id: taskID, Number: 4, Title: "Fix the login"}}
		_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: "Commits could be lost", Status: 409, Code: gen.CommitsMayBeLost, Tasks: &tasks})
	}))
	t.Cleanup(srv.Close)
	cs := connectTo(t, srv.URL)
	res := callTool(t, cs, "runner_delete", map[string]any{"ref": runnerID.String()})
	if !res.IsError || !strings.Contains(text(res), "commits_may_be_lost") || !strings.Contains(text(res), "#4 Fix the login") {
		t.Errorf("without discard_unpushed: %s", text(res))
	}
	res = callTool(t, cs, "runner_delete", map[string]any{"ref": runnerID.String(), "discard_unpushed": true})
	if res.IsError || !strings.Contains(text(res), runnerID.String()) {
		t.Errorf("with discard_unpushed: %s", text(res))
	}
	if len(query) != 2 || query[1] != "DELETE discard_unpushed=true" {
		t.Errorf("requests = %q", query)
	}
}

func TestTasksSimilarAndTheLikelyDuplicateOfTaskCreate(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "tasks_similar", map[string]any{"title": " Plan ", "project": "shop"})
	if res.IsError || !strings.Contains(text(res), `"number":42`) {
		t.Fatalf("tasks_similar = %s", text(res))
	}
	if c := f.last(); c.path != "/v1/tasks/similar" || !strings.Contains(c.query, "title=Plan&") && !strings.HasSuffix(c.query, "title=Plan") || !strings.Contains(c.query, "project_id=") {
		t.Errorf("call = %+v", c)
	}
	if res := callTool(t, cs, "tasks_similar", map[string]any{"title": "  "}); !res.IsError {
		t.Error("a blank title was accepted")
	}
	callTool(t, cs, "tasks_similar", map[string]any{"title": "Plan", "closed": true})
	if c := f.last(); !strings.Contains(c.query, "closed=true") {
		t.Errorf("call with closed = %+v", c)
	}
	res = callTool(t, cs, "task_create", map[string]any{"project": "shop", "title": "Plan"})
	if res.IsError || !strings.Contains(text(res), `"likely_duplicate":{`) || !strings.Contains(text(res), `"number":7`) {
		t.Errorf("task_create = %s", text(res))
	}
}

func TestTaskAnswersNameTheCountAndTheOriginal(t *testing.T) {
	once := briefTask(gen.Task{Number: 1, ReportCount: 1})
	if once.ReportCount != 0 || once.DuplicateOf != nil {
		t.Errorf("a task reported once = %+v", once)
	}
	got := briefTask(gen.Task{Number: 1, ReportCount: 3, DuplicateOf: &gen.TaskReference{Number: 12}})
	if got.ReportCount != 3 || got.DuplicateOf == nil || got.DuplicateOf.Number != 12 {
		t.Errorf("a reported duplicate = %+v", got)
	}
}

func TestStatisticsAndCancelReasons(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	callTool(t, cs, "task_cancel", map[string]any{"ref": taskID.String(), "reason": "duplicate"})
	if c := f.last(); !strings.HasSuffix(c.path, "/cancel") || !strings.Contains(c.body, `"reason":"duplicate"`) {
		t.Errorf("cancel call = %+v", c)
	}
	callTool(t, cs, "task_cancel", map[string]any{"ref": taskID.String()})
	if c := f.last(); c.body != "" {
		t.Errorf("a cancel without a reason has a body: %+v", c)
	}
	if res := callTool(t, cs, "task_cancel", map[string]any{"ref": taskID.String(), "reason": "boring"}); !res.IsError {
		t.Error("an unknown reason is refused")
	}
	if res := callTool(t, cs, "runs_statistics", map[string]any{"range": "7d", "by": "model"}); !strings.Contains(strings.ReplaceAll(text(res), " ", ""), `"automatic_returns":4`) {
		t.Fatal("automatic return count missing")
	}
	if c := f.last(); c.path != "/v1/runs/statistics" || !strings.Contains(c.query, "group_by=model") || strings.Contains(c.query, "bucket") {
		t.Errorf("statistics call = %+v", c)
	}
	callTool(t, cs, "runs_statistics_tasks", map[string]any{"metric": "returned", "reason": "conflict"})
	if c := f.last(); c.path != "/v1/runs/statistics/tasks" || !strings.Contains(c.query, "metric=returned") || !strings.Contains(c.query, "reason=conflict") {
		t.Errorf("list call = %+v", c)
	}
	callTool(t, cs, "task_rounds", map[string]any{"ref": taskID.String()})
	if c := f.last(); c.method != http.MethodGet || c.path != "/v1/tasks/"+taskID.String()+"/rounds" {
		t.Errorf("rounds call = %+v", c)
	}
}

func TestPriorityGroupTools(t *testing.T) {
	groupID := uuid.MustParse("0192f0a0-0000-7000-8000-0000000000b1")
	projectID := uuid.MustParse("0192f0a0-0000-7000-8000-0000000000b2")
	group := gen.PriorityGroup{Id: groupID, Name: "Customer work", Position: 1, ProjectCount: 2}
	var writes []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			writes = append(writes, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(body)))
		}
		w.Header().Set("Content-Type", "application/json")
		var out any = group
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		case r.URL.Path == "/v1/priority-groups" && r.Method == http.MethodGet:
			out = gen.PriorityGroupList{Items: []gen.PriorityGroup{group}}
		case r.URL.Path == "/v1/priority-groups":
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/v1/projects":
			out = gen.ProjectList{Items: []gen.Project{{Id: projectID, Name: "shop", RunnerIds: []uuid.UUID{}}}}
		case strings.HasSuffix(r.URL.Path, "/priority-group"):
			out = gen.Project{Id: projectID, Name: "shop", RunnerIds: []uuid.UUID{}}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(api.Close)
	cs := connectTo(t, api.URL)

	id, set := groupID.String(), "PUT /v1/projects/"+projectID.String()+"/priority-group "
	for _, tc := range []struct {
		tool  string
		args  map[string]any
		write string
		out   string
	}{
		{"priority_groups_list", map[string]any{}, "", `"project_count":2`},
		{"priority_group_create", map[string]any{"name": "Customer work"}, `POST /v1/priority-groups {"name":"Customer work"}`, `"position":1`},
		{"priority_group_update", map[string]any{"ref": "Customer work", "position": 1}, "PATCH /v1/priority-groups/" + id + ` {"position":1}`, `"position":1`},
		{"priority_group_delete", map[string]any{"ref": id}, "DELETE /v1/priority-groups/" + id + " ", `"projects_without_group":2`},
		{"project_set_priority_group", map[string]any{"ref": "shop", "group": "customer work"}, set + `{"priority_group_id":"` + id + `"}`, `"name":"shop"`},
		{"project_set_priority_group", map[string]any{"ref": "shop"}, set + `{"priority_group_id":null}`, `"name":"shop"`},
	} {
		writes = nil
		res := callTool(t, cs, tc.tool, tc.args)
		if res.IsError || !strings.Contains(text(res), tc.out) {
			t.Errorf("%s %v = %s, want %s", tc.tool, tc.args, text(res), tc.out)
		}
		if got := strings.Join(writes, "\n"); got != tc.write {
			t.Errorf("%s %v wrote %q, want %q", tc.tool, tc.args, got, tc.write)
		}
	}
	for tool, args := range map[string]map[string]any{
		"priority_group_update": {"ref": "Customer work"},
		"priority_group_delete": {"ref": "nobody"},
		"priority_group_create": {"name": " "},
	} {
		writes = nil
		if res := callTool(t, cs, tool, args); !res.IsError || len(writes) != 0 {
			t.Errorf("%s %v = %s, wrote %v", tool, args, text(res), writes)
		}
	}
}

func TestTaskLevel(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	path := "/v1/tasks/" + taskID.String() + "/level"
	res := callTool(t, cs, "task_level", map[string]any{"ref": taskID.String(), "level": "urgent", "log_reason": "Work stands still."})
	if c := f.last(); res.IsError || c.method != http.MethodPut || c.path != path || !strings.Contains(c.body, `"level":"urgent"`) {
		t.Fatalf("task_level: %+v %s", c, text(res))
	}
	res = callTool(t, cs, "task_pass_on", map[string]any{"ref": taskID.String(), "reason": "Decide.", "level": "important"})
	if c := f.last(); res.IsError || !strings.Contains(c.body, `"level":"important"`) {
		t.Fatalf("task_pass_on: %+v %s", c, text(res))
	}
	if res := callTool(t, cs, "task_level", map[string]any{"ref": taskID.String(), "level": "loud"}); !res.IsError {
		t.Error("accepted the level loud")
	}
	f.problem = map[string]gen.ErrorCode{path: gen.InvalidState}
	if res := callTool(t, cs, "task_level", map[string]any{"ref": taskID.String(), "level": "urgent"}); !res.IsError || !strings.Contains(text(res), "The step changed") {
		t.Errorf("refusal = %s", text(res))
	}
}

func TestTaskShowCarriesTheHandover(t *testing.T) {
	cs := connect(t, &fakeAPI{})
	res := callTool(t, cs, "task_show", map[string]any{"ref": taskID.String()})
	if res.IsError || !strings.Contains(text(res), `"handover":{`) {
		t.Errorf("task_show: %s", text(res))
	}
}

func TestTaskCreateAnswersTheWebAddress(t *testing.T) {
	address := "https://app.example.com/tasks/" + taskID.String()
	for _, sent := range []*string{&address, nil} {
		cs := connect(t, &fakeAPI{webURL: sent})
		res := callTool(t, cs, "task_create", map[string]any{"project": "shop", "title": "Plan"})
		got := text(res)
		if res.IsError || (sent != nil) != strings.Contains(got, `"web_url":"`+address+`"`) || (sent == nil && strings.Contains(got, "web_url")) {
			t.Errorf("task_create with %v = %s", sent != nil, got)
		}
	}
}

func TestRunnerSetWritesAndRemovesTheHours(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	hours := map[string]any{"time_zone": "Europe/Berlin", "windows": []any{map[string]any{"days": []any{"sat", "sun"}, "from": "00:00", "to": "00:00"}}}
	for want, args := range map[string]map[string]any{
		`"hours":{"time_zone":"Europe/Berlin","windows":[{"days":["sat","sun"],"from":"00:00","to":"00:00"}]}`: {"ref": "workstation", "hours": hours},
		`"hours":null`: {"ref": "workstation", "remove_hours": true},
	} {
		if res := callTool(t, cs, "runner_set", args); res.IsError {
			t.Fatal(text(res))
		}
		if c := f.last(); c.method != http.MethodPut || !strings.Contains(c.body, want) {
			t.Errorf("body = %s, want %s", c.body, want)
		}
	}
	before := len(f.calls)
	if res := callTool(t, cs, "runner_set", map[string]any{"ref": "workstation", "hours": hours, "remove_hours": true}); !res.IsError || len(f.calls) != before {
		t.Errorf("both: error %v", res.IsError)
	}
}

func TestAccountNameErrorDetail(t *testing.T) {
	t.Parallel()
	detail := "Choose another one."
	for _, tc := range []struct {
		name   string
		code   gen.FieldErrorCode
		detail *string
		want   string
	}{
		{"history", gen.NameInHistory, &detail, "name_in_history. Choose another one."},
		{"missing", gen.NameInHistory, nil, "name_in_history"},
		{"empty", gen.NameInHistory, new(string), "name_in_history"},
		{"duplicate", gen.NotUnique, &detail, "not_unique"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &cli.ProblemError{Status: 400, Code: gen.ValidationFailed, Title: "Invalid", Fields: []gen.FieldError{{Field: "name", Code: tc.code, Detail: tc.detail}}}
			if got, want := toolError(p).Error(), "validation_failed: Invalid.; name: "+tc.want; got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func missingProgram() gen.RunnerSignIn {
	return gen.RunnerSignIn{State: gen.RunnerSignInStateUnknown, Reason: ptr(string(gen.ProgramMissing))}
}

func (f *fakeAPI) runner() gen.Runner {
	r := testRunner()
	if f.programMissing {
		for i := range r.Capacity {
			r.Capacity[i].SignIn = missingProgram()
		}
	}
	return r
}

func (f *fakeAPI) account() gen.ProviderAccount {
	a := providerAccount()
	if f.programMissing {
		a.Runners[0].SignIn = missingProgram()
	}
	return a
}

func TestReadsNameAMissingProgram(t *testing.T) {
	cs := connect(t, &fakeAPI{programMissing: true})
	for tool, args := range map[string]map[string]any{
		"list_provider_accounts": {},
		"runners_list":           {},
		"runner_show":            {"ref": "workstation"},
		"runner_check_sign_in":   {"ref": "workstation"},
		"host_show":              {"ref": "build-01"},
	} {
		res := callTool(t, cs, tool, args)
		if res.IsError || !strings.Contains(text(res), `"reason":"program_missing"`) || strings.Contains(text(res), `"signed_out"`) {
			t.Errorf("%s: %v %s", tool, res.IsError, text(res))
		}
	}
	row := (&fakeAPI{programMissing: true}).account().Runners
	if got := signInHints(row); len(got) != 0 {
		t.Errorf("a sign-in hint for a missing program: %q", got)
	}
}
