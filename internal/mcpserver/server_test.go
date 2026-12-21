// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	iniID    = uuid.MustParse("0192f0a0-0000-7000-8000-000000000107")
	reqID    = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000aa")
	runnerID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000c1")
	at       = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
)

// wantTools is the exact tool list. It has no tool that approves.
var wantTools = []string{
	"status", "projects_list", "project_show",
	"list_provider_accounts", "add_provider_account", "update_provider_account", "remove_provider_account", "attach_provider_account", "detach_provider_account",
	"initiatives_list", "initiative_show", "initiative_create", "initiative_save_round", "initiative_answer", "initiative_request_changes", "initiative_cancel",
	"tasks_list", "task_show", "task_create", "task_respond", "task_comment", "task_move", "task_rebind", "task_escalate", "task_retry", "task_cancel", "task_update", "task_park", "task_start",
	"runs_list", "run_show", "run_recording", "run_stop",
}

type call struct{ method, path, query, body string }

type fakeAPI struct {
	mu    sync.Mutex
	calls []call
	// problem answers every call of the path with a problem.
	problem map[string]gen.ErrorCode
	// recording is the terminal output of the run.
	recording []byte
}

var projectID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f1")

var runID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e2")

func testSession() gen.Session {
	number := 42
	return gen.Session{
		Id: uuid.New(), TaskNumber: &number, StepKey: "implement", RunnerId: runnerID,
		Runs: []gen.Run{{Id: runID, State: gen.RunStateRunning, CreatedAt: at, StartedAt: &at}},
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
		_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: "The step changed", Status: 409, Code: code})
		return
	}
	task := gen.Task{
		Id: taskID, Number: 42, Title: "Plan", State: gen.TaskStateActive, Priority: gen.Normal, CreatedAt: at, UpdatedAt: at, Actions: []gen.TaskAction{},
		PendingRequest: &gen.HumanRequest{Id: reqID, Kind: gen.Approval, Outcomes: []string{"approve", "reject"}},
	}
	ini := gen.Initiative{Id: iniID, Number: 7, Title: "I", State: gen.InitiativeStateAsking, CreatedAt: at, UpdatedAt: at, StateChangedAt: at, Rounds: []gen.Round{}}
	switch p := r.URL.Path; {
	case p == "/v1/inbox":
		reply(200, gen.InboxList{Total: 1, Items: []gen.InboxItem{{Task: gen.TaskSummary{Number: 42, Title: "Plan"}, ProjectName: "shop", Reason: gen.InboxReasonHumanStep, WaitingSince: at}}})
	case p == "/v1/inbox/done":
		reply(200, gen.InboxDoneList{Items: []gen.InboxDoneItem{}})
	case p == "/v1/initiatives" && r.Method == http.MethodGet:
		reply(200, gen.InitiativeList{Items: []gen.InitiativeSummary{{Id: iniID, Number: 7, Title: "I", State: gen.InitiativeStateAsking, StateChangedAt: at}}})
	case p == "/v1/initiatives":
		reply(201, ini)
	case strings.HasPrefix(p, "/v1/initiatives/"):
		reply(200, ini)
	case p == "/v1/tasks" && r.Method == http.MethodGet:
		reply(200, gen.TaskList{Items: []gen.TaskSummary{{Id: taskID, Number: 42, Title: "Plan"}}})
	case strings.HasPrefix(p, "/v1/tasks/") && strings.HasSuffix(p, "/comments"):
		reply(201, gen.Comment{Id: uuid.New(), Body: "x"})
	case strings.HasPrefix(p, "/v1/tasks/"):
		reply(200, task)
	case p == "/v1/runners":
		reply(200, gen.RunnerList{Items: []gen.Runner{{Id: runnerID, Name: "workstation"}}})
	case p == "/v1/provider-accounts" && r.Method == http.MethodGet:
		reply(200, []gen.ProviderAccount{providerAccount()})
	case p == "/v1/provider-accounts":
		reply(201, providerAccount())
	case strings.Contains(p, "/runners/") && r.Method == http.MethodPut:
		reply(200, providerAccount().Runners[0])
	case strings.HasPrefix(p, "/v1/provider-accounts/") && r.Method == http.MethodDelete:
		w.WriteHeader(204)
	case strings.HasPrefix(p, "/v1/provider-accounts/") && r.Method == http.MethodPatch:
		reply(200, providerAccount())
	case p == "/v1/projects":
		items := []gen.Project{{Id: uuid.New(), Name: "shop", RunnerIds: []uuid.UUID{}}}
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

func connect(t *testing.T, f *fakeAPI) *mcp.ClientSession {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(api.Close)
	s := New(cli.NewClient(cli.Config{Server: api.URL, Token: "wkp_x"}, "test"), "test")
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
		case "status", "projects_list", "project_show", "list_provider_accounts", "initiatives_list", "initiative_show", "tasks_list", "task_show", "runs_list", "run_show", "run_recording":
			if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
				t.Errorf("%s is not read only", tool.Name)
			}
		case "task_cancel", "initiative_cancel", "run_stop", "remove_provider_account", "detach_provider_account":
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

func TestStatusToolCallsThreePaths(t *testing.T) {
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
	if strings.Join(paths, ",") != "/v1/inbox,/v1/inbox/done,/v1/initiatives" {
		t.Errorf("paths = %v", paths)
	}
	if !strings.Contains(text(res), `"needs_you"`) || !strings.Contains(text(res), `"total":1`) {
		t.Errorf("result = %s", text(res))
	}
}

func TestInitiativeAnswerPath(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "initiative_answer", map[string]any{
		"ref": "#7", "round": 2, "decide_all_open": true,
		"answers": []map[string]any{{"question_id": "q1", "selected": []string{"Cursor"}}},
	})
	if res.IsError {
		t.Fatal(text(res))
	}
	c := f.last()
	if c.method != http.MethodPost || c.path != "/v1/initiatives/"+iniID.String()+"/answers" {
		t.Errorf("call = %+v", c)
	}
	var body gen.AnswerRound
	_ = json.Unmarshal([]byte(c.body), &body)
	if body.Round != 2 || len(body.Answers) != 1 || body.DecideAllOpen == nil || !*body.DecideAllOpen {
		t.Errorf("body = %s", c.body)
	}
}

func TestInitiativeSaveRoundAndChanges(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "initiative_save_round", map[string]any{"ref": "7", "concept": map[string]any{
		"concept": "C", "acceptance_criteria": []string{"a"}, "out_of_scope": []string{}, "cost_frame": map[string]any{"text": "small"},
		"project_ids": []string{taskID.String()},
	}})
	if res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.path != "/v1/initiatives/"+iniID.String()+"/rounds" || !strings.Contains(c.body, `"concept":"C"`) || !strings.Contains(c.body, taskID.String()) {
		t.Errorf("call = %+v", c)
	}
	if res := callTool(t, cs, "initiative_save_round", map[string]any{"ref": "7"}); !res.IsError {
		t.Error("a round without questions and concept is refused")
	}
	// The concept of the fake has no version: changes cannot be asked for.
	if res := callTool(t, cs, "initiative_request_changes", map[string]any{"ref": "7", "comment": "x"}); !res.IsError {
		t.Error("request changes without a concept is refused")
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

func TestInvalidAttentionAudience(t *testing.T) {
	t.Parallel()
	s := New(nil, "test")
	for _, invalid := range []tasksListIn{
		{Attention: "other"}, {Attention: 12}, {Attention: "owner", States: []string{"active"}},
	} {
		if _, err := s.tasksList(t.Context(), invalid); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
}

func TestAttentionAudience(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	for _, audience := range []string{"owner", "operator", "all"} {
		res := callTool(t, cs, "tasks_list", map[string]any{"attention": audience})
		if res.IsError || !strings.Contains(f.last().query, "audience="+audience) {
			t.Fatalf("list %s: %s", audience, text(res))
		}
	}
	res := callTool(t, cs, "task_escalate", map[string]any{"ref": taskID.String(), "reason": "Release now?"})
	if c := f.last(); res.IsError || !strings.HasSuffix(c.path, "/escalate") || !strings.Contains(c.body, "Release now?") {
		t.Fatalf("escalate: %+v", c)
	}
}

func TestTaskActionsHitTheirPaths(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	for tool, path := range map[string]string{"task_retry": "retry", "task_cancel": "cancel", "task_park": "defer", "task_start": "activate"} {
		if res := callTool(t, cs, tool, map[string]any{"ref": taskID.String()}); res.IsError {
			t.Fatalf("%s: %s", tool, text(res))
		}
		if c := f.last(); c.method != http.MethodPost || c.path != "/v1/tasks/"+taskID.String()+"/"+path {
			t.Errorf("%s: call = %+v", tool, c)
		}
	}
	callTool(t, cs, "task_update", map[string]any{"ref": taskID.String(), "priority": "high"})
	if c := f.last(); c.method != http.MethodPatch || !strings.Contains(c.body, `"priority":"high"`) {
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

func TestRunTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	res := callTool(t, cs, "runs_list", map[string]any{"task": taskID.String(), "running": true, "runner": "workstation"})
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
	if !strings.Contains(query, "running=true") || !strings.Contains(query, "task_id="+taskID.String()) || !strings.Contains(query, "runner_id="+runnerID.String()) {
		t.Errorf("query = %q", query)
	}
	if res := callTool(t, cs, "run_show", map[string]any{"run": runID.String()}); res.IsError || !strings.Contains(text(res), `"state":"running"`) {
		t.Errorf("run_show: %s", text(res))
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
	return gen.ProviderAccount{
		Name: "simon-max", Family: gen.Anthropic, Provider: gen.Claude, Billing: gen.ProviderBillingSubscription, ReservePercent: 20,
		Limits: []gen.ProviderLimit{}, Usage: gen.ProviderAccountUsage{},
		Runners: []gen.ProviderAccountRunner{{
			RunnerId: runnerID, RunnerName: "workstation", AgentType: gen.Claude, Slots: 1, SignInCommand: &cmd,
			SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut},
		}},
	}
}

func TestProviderAccountTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	if res := callTool(t, cs, "list_provider_accounts", map[string]any{}); res.IsError || !strings.Contains(text(res), `"simon-max"`) {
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
	if c := f.last(); c.method != http.MethodDelete || c.path != "/v1/provider-accounts/simon-max" {
		t.Errorf("remove call = %+v", c)
	}
	if res := callTool(t, cs, "attach_provider_account", map[string]any{"name": "simon-max", "runner": "nope"}); !res.IsError {
		t.Error("an unknown runner is refused")
	}
}
