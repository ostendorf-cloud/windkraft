// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// statusFake is the fake server with an empty inbox, for a test that answers more calls.
func statusFake(t *testing.T) (*fakeServer, *httptest.Server) {
	t.Helper()
	f, srv := newFake(t)
	f.inbox = nil
	f.answer = func(http.ResponseWriter, *http.Request) bool { return false }
	return f, srv
}

func TestStatus(t *testing.T) {
	f, srv := statusFake(t)
	human := gen.HumanKind("approval")
	reason := gen.AttentionReason("agent_blocked")
	f.inbox = []gen.InboxItem{
		{Task: new(summary(42, task42, "Plan the thing")), ProjectName: new("shop-api"), Reason: gen.InboxReasonHumanStep, HumanKind: &human, WaitingSince: created},
		{Task: func() *gen.TaskSummary {
			s := summary(41, uuid.New(), "Stuck\x1b[2J")
			s.AttentionReason = &reason
			return &s
		}(), ProjectName: new("Blog"), Reason: gen.InboxReasonNeedsAttention, WaitingSince: created},
	}
	waitingForSlot := 3
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/inbox/done" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(gen.InboxDoneList{Total: 6, Items: []gen.InboxDoneItem{{Task: summary(40, uuid.New(), "Done one"), ProjectName: "shop-api", DoneAt: created}}})
			return true
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/scheduler" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(gen.Scheduler{RunningTasks: 24, Waiting: waitingForSlot})
			return true
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/run-blockers" {
			w.Header().Set("Content-Type", "application/json")
			account, runner, version := "claude-a", "build\x1b[2J", "0.5.0"
			apiAccount, bare, laptop, agentType := "codex-api", "bare", "laptop", gen.Codex
			_ = json.NewEncoder(w).Encode(gen.RunBlockerList{Items: []gen.RunBlocker{
				{Kind: gen.RunBlockerKindBillingUnknown, Account: &account},
				{Kind: gen.RunBlockerKindApiWithoutBudget, Account: &apiAccount},
				{Kind: gen.RunBlockerKindCapacityWithoutAccount, RunnerName: &bare, AgentType: &agentType},
				{Kind: gen.RunBlockerKindRunnerNotReady, RunnerName: &laptop, NotReady: &gen.RunnerNotReady{Cause: gen.Disk, Reason: "no space left"}},
				{Kind: gen.RunBlockerKindRunnerOutdated, RunnerName: &runner, Version: &version},
				{Kind: gen.RunBlockerKindRunnerDisconnected, RunnerName: &laptop, Since: new(time.Date(2026, 12, 25, 1, 30, 0, 0, time.UTC))},
			}})
			return true
		}
		return prev(w, r)
	}
	r := run(t, envFor(srv), "", "status")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if !strings.HasPrefix(r.out, "Runs are blocked: 6\n") {
		t.Errorf("status does not list what blocks runs first:\n%s", r.out)
	}
	// Each line names the place of the fix: budgets are set in Settings, not in Providers.
	for _, want := range []string{
		"  Account claude-a has unknown billing. Set its billing in Providers.\n",
		"  Account codex-api is billed by API and has no budget. Set a daily or monthly budget in Settings.\n",
		"  Runner bare has no account for codex. Put an account on it in Providers.\n",
		"  Runner laptop is not ready: " + cli.NotReadyAdvice(gen.Disk) + " no space left\n",
		"(version 0.5.0) is older than the server. Install the runner of the release of the server.\n",
		"  Runner laptop has not been connected since 2026-12-25T01:30:00Z. Check that its host is on and has a network.\n",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("status misses %q:\n%s", want, r.out)
		}
	}
	for _, want := range []string{"Needs you: 2", "Running: 24 (3 waiting for a slot)\n", "#42  shop-api  human_step/approval  Plan the thing", "needs_attention/agent_blocked", "Finished, not seen: 6", "Done one"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("status misses %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "\x1b") {
		t.Errorf("status prints a control character: %q", r.out)
	}
	paths := map[string]string{}
	for _, req := range f.requests {
		paths[req.URL.Path] = req.URL.RawQuery
	}
	if q, asked := paths["/v1/scheduler"]; !asked || q != "" {
		t.Errorf("scheduler query = %q, asked %v", q, asked)
	}
	if q := paths["/v1/inbox"]; q != "audience=person&limit=10" {
		t.Errorf("inbox query = %q", q)
	}
	if q := paths["/v1/inbox/done"]; q != "limit=5" {
		t.Errorf("inbox done query = %q", q)
	}
	r = run(t, envFor(srv), "", "status", "-o", "json")
	var s struct {
		NeedsYou struct {
			Total int               `json:"total"`
			Items []json.RawMessage `json:"items"`
		} `json:"needs_you"`
		Running        int                 `json:"running"`
		WaitingForSlot int                 `json:"waiting_for_slot"`
		DoneUnseen     struct{ Total int } `json:"done_unseen"`
	}
	if err := json.Unmarshal([]byte(r.out), &s); err != nil || s.NeedsYou.Total != 2 || len(s.NeedsYou.Items) != 2 || s.DoneUnseen.Total != 6 || s.Running != 24 || s.WaitingForSlot != 3 {
		t.Fatalf("json status: %v, %+v", err, s)
	}
	if strings.Contains(r.out, "description") {
		t.Errorf("status holds more than counts and short items:\n%s", r.out)
	}

	waitingForSlot = 0
	r = run(t, envFor(srv), "", "status")
	if !strings.Contains(r.out, "Running: 24\n") || strings.Contains(r.out, "waiting for a slot") {
		t.Errorf("status with no waiting task:\n%s", r.out)
	}
}

func TestStatusNamesTheInstance(t *testing.T) {
	f, srv := statusFake(t)
	answer := func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/instance":
			answer(w)
		case "/v1/inbox/done", "/v1/scheduler":
			_, _ = w.Write([]byte(`{}`))
		default:
			return prev(w, r)
		}
		return true
	}
	plain := run(t, envFor(srv), "", "status")
	if plain.code != 0 || !strings.HasPrefix(plain.out, "Needs you: ") {
		t.Fatalf("status without the operation: %d %q %q", plain.code, plain.out, plain.errOut)
	}
	for name, a := range map[string]func(http.ResponseWriter){
		"no label": func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"label":null,"color":null}`)) },
		"failure":  func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
	} {
		answer = a
		if r := run(t, envFor(srv), "", "status"); r.code != 0 || r.out != plain.out || r.errOut != "" {
			t.Errorf("%s: %d %q %q, want the output of today", name, r.code, r.out, r.errOut)
		}
	}
	answer = func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"label":"st\u001bage","color":"orange"}`)) }
	if r := run(t, envFor(srv), "", "status"); r.out != "st age  "+srv.URL+"\n\n"+plain.out {
		t.Errorf("status with a label:\n%q", r.out)
	}
	if r := run(t, envFor(srv), "", "status", "-o", "json"); !strings.Contains(r.out, `"label": "st\u001bage"`) || !strings.Contains(r.out, `"color": "orange"`) {
		t.Errorf("json status: %s", r.out)
	}
}

func TestNoApproveCommand(t *testing.T) {
	_, srv := statusFake(t)
	for _, args := range [][]string{{"tasks", "approve-concept", "7"}, {"approve-concept"}} {
		r := run(t, envFor(srv), "", args...)
		if r.code != exitUsage || !strings.Contains(r.errOut, "unknown command") {
			t.Errorf("%v: exit %d, %q; want an unknown command", args, r.code, r.errOut)
		}
	}
}

func TestMCPNeedsSettingsBeforeItReadsTheInput(t *testing.T) {
	// The reader fails the test when the command reads it.
	r := run(t, map[string]string{}, "must not be read", "mcp")
	if r.code != exitUsage {
		t.Errorf("exit %d, want %d", r.code, exitUsage)
	}
	if r.out != "" {
		t.Errorf("the command wrote %q to the standard output, which carries the protocol", r.out)
	}
}
