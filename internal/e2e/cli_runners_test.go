// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestATokenDisablesAndEnablesARunner calls the server with an API token the way the command
// windkraft does: it finds the runner, switches it off and on again, and the account and the
// capacities stay as they were.
func TestATokenDisablesAndEnablesARunner(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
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
		if got.Account != before.Account || got.ReadAccess != before.ReadAccess || got.Name != before.Name || len(got.Capacity) != len(before.Capacity) {
			t.Fatalf("the runner changed more than enabled: %+v, before %+v", got, before)
		}
		for i, cp := range got.Capacity {
			if cp.AgentType != before.Capacity[i].AgentType || cp.Slots != before.Capacity[i].Slots || cp.Account != before.Capacity[i].Account {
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
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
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
