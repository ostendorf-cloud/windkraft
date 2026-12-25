// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestUsageReviewCommands(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	count := int64(3)
	waited := 5430.0
	review := gen.UsageReview{
		Id: id, State: gen.ReviewDone, From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC),
		Numbers: &gen.UsageReviewNumbers{
			MissingSignals: 3, Totals: gen.UsageReviewRow{Runs: &count, TotalTokens: &count},
			PersonWait: &gen.UsageReviewPersonWait{
				Seconds: &waited, DoneTasks: 4, UnknownTasks: 1,
				Tasks: []gen.UsageReviewTaskWait{{TaskId: uuid.New(), TaskNumber: 12, Name: "Slow\x1b[2J answer", Seconds: 20}},
			},
		},
		Findings: []gen.UsageReviewFinding{{
			Number: 1, Title: "Repeated\x1b[2J checks", Cause: "A flaky check.",
			Refs:     []gen.UsageReviewRow{{Id: "check:test", Count: &count}},
			Proposal: gen.UsageReviewProposal{Kind: gen.ProposalCheck, Title: "Fix the check", Text: "Wait for the event."},
		}},
	}
	var (
		mu     sync.Mutex
		bodies = map[string]string{}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		mu.Lock()
		bodies[key] = string(raw)
		mu.Unlock()
		status, body := http.StatusOK, any(nil)
		switch key {
		case "GET /v1/usage/reviews":
			body = gen.UsageReviewList{Items: []gen.UsageReview{review}}
		case "GET /v1/usage/reviews/" + id.String():
			body = review
		case "POST /v1/usage/reviews":
			status, body = http.StatusCreated, review
		case "GET /v1/projects":
			body = gen.ProjectList{Items: []gen.Project{project(uuid.New(), "shop")}}
		case "POST /v1/usage/reviews/" + id.String() + "/findings/1/task":
			status, body = http.StatusCreated, gen.Task{Number: 7, Title: "Fix the check"}
		case "GET /v1/settings":
			body = gen.Settings{UsageReview: &gen.UsageReviewSettings{Run: &gen.RunChoice{Provider: "claude"}}}
		case "PUT /v1/settings":
			body = gen.Settings{UsageReview: &gen.UsageReviewSettings{Weekly: true, Run: &gen.RunChoice{Provider: "claude"}}}
		default:
			status = http.StatusNotFound
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	sent := func(key string) string {
		mu.Lock()
		defer mu.Unlock()
		return bodies[key]
	}

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"usage-reviews", "list"}, []string{id.String(), "done", "2026-01-01 00:00Z"}},
		{[]string{"usage-reviews", "show"}, []string{"1. Repeated", "3 signals with the fewest tokens were left out", "waiting for answers and approvals: 91 minutes, done tasks: 4", "done tasks with an unknown wait: 1", "#12 Slow [2J answer: 1 minute", "check:test: 3 times", "proposal (check): Fix the check"}},
		{[]string{"usage-reviews", "show", id.String(), "-o", "json"}, []string{`"state": "done"`}},
		{[]string{"usage-reviews", "run"}, []string{"waits for its run"}},
		{[]string{"usage-reviews", "create-task", id.String(), "1", "--project", "shop"}, []string{"task #7"}},
		{[]string{"usage-reviews", "settings"}, []string{"weekly: off", "provider=claude"}},
		{[]string{"usage-reviews", "settings", "--weekly", "on"}, []string{"weekly: on"}},
	} {
		r := run(t, envFor(srv), "", tc.args...)
		if r.code != 0 {
			t.Fatalf("%v: exit %d: %s", tc.args, r.code, r.errOut)
		}
		for _, want := range tc.want {
			if !strings.Contains(r.out, want) {
				t.Errorf("%v misses %q:\n%s", tc.args, want, r.out)
			}
		}
		if strings.Contains(r.out, "\x1b") {
			t.Errorf("%v: control characters in %q", tc.args, r.out)
		}
	}
	// What the switch does not name stays.
	got := sent("PUT /v1/settings")
	if strings.TrimSpace(got) != `{"usage_review":{"run":{"provider":"claude"},"weekly":true}}` {
		t.Errorf("the settings sent = %s", got)
	}
	// --priority is read as tasks create reads it.
	create := []string{"usage-reviews", "create-task", id.String(), "1", "--project", "shop", "--priority"}
	task := "POST /v1/usage/reviews/" + id.String() + "/findings/1/task"
	if r := run(t, envFor(srv), "", append(create, "High")...); r.code != 0 {
		t.Errorf("--priority High: exit %d: %s", r.code, r.errOut)
	}
	if got := sent(task); !strings.Contains(got, `"priority":"high"`) {
		t.Errorf("the task sent = %s", got)
	}
	mu.Lock()
	clear(bodies)
	mu.Unlock()
	if r := run(t, envFor(srv), "", append(create, "asap")...); r.code != exitUsage {
		t.Errorf("--priority asap: exit %d: %s", r.code, r.errOut)
	}
	mu.Lock()
	if len(bodies) != 0 {
		t.Errorf("--priority asap made requests: %v", bodies)
	}
	mu.Unlock()
	for _, args := range [][]string{
		{"usage-reviews", "run", "--from", "2026-01-01T00:00:00Z"},
		{"usage-reviews", "settings", "--weekly", "maybe"},
		{"usage-reviews", "create-task", id.String(), "1"},
		{"usage-reviews", "show", "newest"},
	} {
		if r := run(t, envFor(srv), "", args...); r.code == 0 {
			t.Errorf("%v succeeded: %s", args, r.out)
		}
	}
}
