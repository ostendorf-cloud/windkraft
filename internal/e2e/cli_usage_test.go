// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestATokenReadsUsageBudgetsAndScheduler calls the server with an API token
// the way `windkraft usage` and `windkraft scheduler` do, after a run ended.
func TestATokenReadsUsageBudgetsAndScheduler(t *testing.T) {
	w := newWorld(t, 2)
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"no_questions","comment":"Nothing to ask."}`},
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"planned","comment":"Plan ready.","description":"## Plan","branch":"feat/some-change"}`},
	)
	task := w.newTask("Count my usage")
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

	report, err := c.Usage(t.Context(), windkraftcli.UsageQuery{By: "task"})
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	groups := report.Groups
	if report.Totals.Runs < 2 || len(groups) != 1 || groups[0].Key != task.Id.String() || groups[0].Runs != report.Totals.Runs {
		t.Errorf("Usage = %+v, groups %+v", report.Totals, groups)
	}
	series, err := c.UsageSeries(t.Context(), windkraftcli.UsageSeriesQuery{By: "task"}, time.Now())
	if err != nil {
		t.Fatalf("UsageSeries: %v", err)
	}
	var runs int64
	for _, p := range series.Points {
		if p.Key == nil || *p.Key != task.Id.String() {
			t.Errorf("point of another task: %+v", p)
		}
		runs += p.Runs
	}
	// The numbers of the whole range come only without a group.
	whole, err := c.Usage(t.Context(), windkraftcli.UsageQuery{})
	if err != nil || whole.Previous == nil || whole.Averages == nil || whole.FailedOrRepeated == nil || report.Averages != nil {
		t.Errorf("Usage = %+v, %v; grouped averages %v", whole, err, report.Averages)
	}
	if runs != report.Totals.Runs || series.Totals.Runs != report.Totals.Runs {
		t.Errorf("UsageSeries counts %d runs, totals %d, the report %d", runs, series.Totals.Runs, report.Totals.Runs)
	}
	used, err := c.TaskUsage(t.Context(), task.Id)
	if err != nil || used.Total.Runs != report.Totals.Runs || len(used.Steps) == 0 {
		t.Errorf("TaskUsage = %+v, %v; want %d runs", used, err, report.Totals.Runs)
	}
	if got, err := c.Budgets(t.Context()); err != nil || got == nil || len(got) != 0 {
		t.Errorf("Budgets = %+v, %v", got, err)
	}
	if got, err := c.Scheduler(t.Context()); err != nil || got.Paused || len(got.AgentTypes) == 0 {
		t.Errorf("Scheduler = %+v, %v", got, err)
	}
}

// TestASessionOutsideWindkraftReportsItsUsage sets a folder of Claude Code up
// with the token of a computer, runs what the hook and the sender do and reads
// the report the way `windkraft usage external` does.
func TestASessionOutsideWindkraftReportsItsUsage(t *testing.T) {
	w := newWorld(t, 1)
	reporter, _, err := w.tokens.CreateUsageReporter(t.Context(), w.user, "laptop", "personal")
	if err != nil {
		t.Fatalf("CreateUsageReporter: %v", err)
	}
	dir := t.TempDir()
	claude, config, server := filepath.Join(dir, "claude"), filepath.Join(dir, "config"), "http://"+w.addr
	setup, err := windkraftcli.EnableReport(t.Context(), config, claude, server, reporter, "/usr/bin/windkraft", "e2e")
	if err != nil || setup.Name != "laptop" || setup.Account != "personal" {
		t.Fatalf("EnableReport = %+v, %v", setup, err)
	}
	transcript := filepath.Join(claude, "projects", "p", "session.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","requestId":"req_outside","sessionId":"session","timestamp":"` + time.Now().UTC().Format(time.RFC3339) +
		`","message":{"model":"claude-sonnet-5-6","usage":{"input_tokens":7,"output_tokens":11}}}` + "\n"
	if err := os.WriteFile(transcript, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	// The run of the test itself may name a brief: the lookup of the hook is empty.
	noEnv := func(string) (string, bool) { return "", false }
	if !windkraftcli.NoteSession(setup.Path, strings.NewReader(`{"transcript_path":"`+filepath.ToSlash(transcript)+`"}`), noEnv) {
		t.Fatal("NoteSession has nothing to send")
	}
	if err := windkraftcli.SendUsage(t.Context(), setup.Path, "e2e"); err != nil {
		t.Fatalf("SendUsage: %v", err)
	}

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: server, Token: windkraftcli.Secret(secret)}, "e2e")
	external, err := c.ExternalUsage(t.Context(), windkraftcli.ExternalUsageQuery{})
	if err != nil || len(external.Rows) != 1 || external.Rows[0].Name != "laptop" || external.Totals.InputTokens != 7 || external.Totals.OutputTokens != 11 {
		t.Errorf("ExternalUsage = %+v, %v", external, err)
	}
	for sessions, want := range map[string]int64{"": 7, "external": 7, "runs": 0} {
		report, err := c.Usage(t.Context(), windkraftcli.UsageQuery{Sessions: sessions})
		if err != nil || report.Totals.InputTokens != want || report.Totals.Runs != 0 {
			t.Errorf("Usage with sessions %q = %+v, %v; want %d input tokens", sessions, report.Totals, err, want)
		}
	}
}
