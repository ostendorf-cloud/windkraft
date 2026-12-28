// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/mcpserver"
)

// TestATokenDisablesAndEnablesARunner calls the server with an API token the way the command
// windkraft does: it finds the runner, switches it off and on again, and the account and the
// capacities stay as they were.
func TestATokenDisablesAndEnablesARunner(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

	runners, err := c.ListRunners(t.Context())
	if err != nil {
		t.Fatalf("ListRunners: %v", err)
	}
	var before gen.Runner
	for _, r := range runners {
		if r.Id == w.runner.Id {
			before = r
		}
	}
	if before.Id != w.runner.Id {
		t.Fatalf("ListRunners = %+v lacks the runner", runners)
	}
	if len(before.Capacity) == 0 {
		t.Fatalf("the runner has no capacity: %+v", before)
	}

	// A priority that is not 0, so that a write which drops it shows.
	if before, err = c.ChangeRunner(t.Context(), before.Name, func(w *gen.RunnerWrite) error {
		priority := 5
		w.Priority = &priority
		return nil
	}); err != nil || before.Priority != 5 {
		t.Fatalf("ChangeRunner(priority=5) = %+v, %v", before, err)
	}

	for _, enabled := range []bool{false, true} {
		changed, err := c.ChangeRunner(t.Context(), before.Name, func(w *gen.RunnerWrite) error {
			w.Enabled = enabled
			return nil
		})
		if err != nil || changed.Enabled != enabled {
			t.Fatalf("ChangeRunner(enabled=%v) = %+v, %v", enabled, changed, err)
		}
		got, err := c.GetRunner(t.Context(), before.Id)
		if err != nil || got.Enabled != enabled {
			t.Fatalf("GetRunner after enabled=%v: %+v, %v", enabled, got, err)
		}
		if got.ReadAccess != before.ReadAccess || got.Name != before.Name || got.Priority != before.Priority || len(got.Capacity) != len(before.Capacity) {
			t.Fatalf("the runner changed more than enabled: %+v, before %+v", got, before)
		}
		for i, cp := range got.Capacity {
			if cp.AgentType != before.Capacity[i].AgentType || cp.Slots != before.Capacity[i].Slots || !reflect.DeepEqual(cp.Account, before.Capacity[i].Account) {
				t.Errorf("capacity[%d] = %+v, before %+v", i, cp, before.Capacity[i])
			}
		}
	}
	series, err := c.RunnerMetrics(t.Context(), before.Id, "1h")
	if err != nil || series.Range != gen.RunnerMetricsRangeN1h {
		t.Errorf("RunnerMetrics = %+v, %v", series, err)
	}
}

// TestATokenDeletesARunner deletes a connected runner the way `windkraft runners delete` does: it
// is refused while enabled, and while work of a task may exist only there until that is confirmed.
func TestATokenDeletesARunner(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

	// A stopped run leaves a task whose work may exist only on the runner.
	w.script(agentEntry{Mode: "hang"})
	task := w.newTask("Stopped")
	var run uuid.UUID
	w.eventually("a running run", func() bool {
		got := w.task(task.Id)
		if got.CurrentRunId == nil || w.starts() == 0 {
			return false
		}
		run = *got.CurrentRunId
		return true
	})
	post[gen.Run](w, "/runs/"+run.String()+"/stop", nil, http.StatusOK)
	w.waitState(task.Id, "needs_attention")

	var problem *windkraftcli.ProblemError
	if err := c.DeleteRunner(t.Context(), w.runner.Id, false); !errors.As(err, &problem) || problem.Code != gen.InvalidState {
		t.Fatalf("delete of an enabled runner = %v", err)
	}
	if _, err := c.ChangeRunner(t.Context(), w.runner.Name, func(r *gen.RunnerWrite) error {
		r.Enabled = false
		return nil
	}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	err = c.DeleteRunner(t.Context(), w.runner.Id, false)
	if !errors.As(err, &problem) || problem.Code != gen.CommitsMayBeLost || len(problem.Tasks) != 1 || problem.Tasks[0].Id != task.Id {
		t.Fatalf("delete with work at risk = %v", err)
	}
	// Without an upgrade the server does not connect the runner, it only checks the token.
	connect := func() int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+w.addr+"/v1/runner/connect", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+w.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := connect(); got == http.StatusUnauthorized {
		t.Fatalf("the token is refused before the delete: %d", got)
	}
	if err := c.DeleteRunner(t.Context(), w.runner.Id, true); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := connect(); got != http.StatusUnauthorized {
		t.Errorf("connect with the token of the deleted runner = %d, want 401", got)
	}
	if got := w.task(task.Id); got.RunnerId != nil {
		t.Errorf("the task is still bound to %v", got.RunnerId)
	}
	runners, err := c.ListRunners(t.Context())
	if err != nil || len(runners) != 0 {
		t.Errorf("runners = %+v, %v", runners, err)
	}
	if _, err := c.GetRunner(t.Context(), w.runner.Id); !errors.As(err, &problem) || problem.Code != gen.NotFound {
		t.Errorf("get of the deleted runner = %v", err)
	}
}

// TestAnAccountListsARunnerOnce creates a runner the way the form does, with every program and
// 0 slots for three of them, and reads the accounts the way `windkraft providers list` and the MCP
// tool list_provider_accounts do.
func TestAnAccountListsARunnerOnce(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx := t.Context()
	created, err := c.CreateRunner(ctx, gen.RunnerWrite{
		Name: "four-programs", Enabled: true, ReadAccess: true,
		Capacity: []gen.RunnerCapacity{{AgentType: gen.Claude, Slots: 2}, {AgentType: gen.Codex}, {AgentType: gen.Opencode}, {AgentType: gen.Antigravity}},
	})
	if err != nil {
		t.Fatalf("CreateRunner: %v", err)
	}
	once := func(where string, accounts []gen.ProviderAccount) {
		t.Helper()
		var listed []string
		for _, a := range accounts {
			for _, r := range a.Runners {
				if r.RunnerId == created.Runner.Id {
					listed = append(listed, a.Name+" "+string(r.AgentType))
				}
			}
		}
		if got := strings.Join(listed, ", "); got != "personal claude" {
			t.Errorf("%s lists the runner as %q, want once under personal", where, got)
		}
	}

	accounts, err := c.ListProviderAccounts(ctx)
	if err != nil {
		t.Fatalf("ListProviderAccounts: %v", err)
	}
	once("providers list", accounts)

	client, server := mcp.NewInMemoryTransports()
	if _, err := mcpserver.New(c, "e2e").MCP().Connect(ctx, server, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil).Connect(ctx, client, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_provider_accounts", Arguments: map[string]any{}})
	if err != nil || res.IsError || len(res.Content) == 0 {
		t.Fatalf("list_provider_accounts = %+v, %v", res, err)
	}
	body := res.Content[0].(*mcp.TextContent).Text
	var listed []gen.ProviderAccount
	if err := json.Unmarshal([]byte(body), &listed); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	once("list_provider_accounts", listed)
}
