// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"errors"
	"testing"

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
// is refused while enabled, then it is gone and its connection ends.
func TestATokenDeletesARunner(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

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
	if err := c.DeleteRunner(t.Context(), w.runner.Id, false); err != nil {
		t.Fatalf("delete: %v", err)
	}
	runners, err := c.ListRunners(t.Context())
	if err != nil || len(runners) != 0 {
		t.Errorf("runners = %+v, %v", runners, err)
	}
	if _, err := c.GetRunner(t.Context(), w.runner.Id); !errors.As(err, &problem) || problem.Code != gen.NotFound {
		t.Errorf("get of the deleted runner = %v", err)
	}
}
