// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// reportAPI answers the run reports and keeps the queries it got.
type reportAPI struct {
	mu      sync.Mutex
	queries []url.Values
}

func (r *reportAPI) server(t *testing.T) map[string]string {
	t.Helper()
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	number, title := int64(42), "Long\x1b[31m title"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		var answer any
		switch req.URL.Path {
		case "/v1/runners":
			answer = gen.RunnerList{Items: []gen.Runner{{Id: runnerID, Name: "workstation"}}}
		case "/v1/runs/activity":
			r.queries = append(r.queries, req.URL.Query())
			answer = gen.RunActivity{GroupBy: gen.RunGroupByStep, Points: []gen.RunActivityPoint{
				{Start: at, Key: "implement", Label: "Implement", Average: 1.5, Peak: 3},
				{Start: at, Key: "@chat", Label: "Conversation", Average: 0.25, Peak: 1},
			}}
		case "/v1/runs/endings":
			r.queries = append(r.queries, req.URL.Query())
			answer = gen.RunEndings{
				Points: []gen.RunEndingPoint{{Start: at, Done: 2, Timeout: 1}},
				Totals: gen.RunEndingCounts{Done: 2, Timeout: 1},
				Timeouts: []gen.TimedOutRun{{
					RunId: runID, SessionId: sessionID, TaskNumber: &number, TaskTitle: &title, StepKey: "implement",
					StepName: "Implement", RunnerName: "workstation", EndedAt: at.Add(time.Hour), RunSeconds: 3600,
				}},
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(s.Close)
	return map[string]string{"WINDKRAFT_SERVER": s.URL, "WINDKRAFT_TOKEN": "wk_test"}
}

func TestRunsActivity(t *testing.T) {
	api := &reportAPI{}
	env := api.server(t)
	res := run(t, env, "", "runs", "activity", "--by", "step", "--range", "7d", "--runner", "workstation", "--account", "claude-a")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	for _, want := range []string{"START", "STEP", "AVERAGE", "PEAK", "2026-12-21 10:00", "Implement", "1.50", "Earlier chat", "0.25"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	q := api.queries[0]
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	to, _ := time.Parse(time.RFC3339, q.Get("to"))
	if q.Get("bucket") != "1h" || q.Get("group_by") != "step" || q.Get("runner") != runnerID.String() ||
		q.Get("account") != "claude-a" || to.Sub(from) != 7*24*time.Hour || !to.After(time.Now()) || to.Minute() != 0 {
		t.Errorf("query %v", q)
	}

	res = run(t, env, "", "runs", "activity", "-o", "json")
	var out gen.RunActivity
	if err := json.Unmarshal([]byte(res.out), &out); err != nil || len(out.Points) != 2 {
		t.Errorf("json: %v\n%s", err, res.out)
	}
	if q := api.queries[1]; q.Get("bucket") != "15m" || q.Get("group_by") != "runner" {
		t.Errorf("default query %v", q)
	}
}

func TestRunsEndings(t *testing.T) {
	api := &reportAPI{}
	res := run(t, api.server(t), "", "runs", "endings")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	for _, want := range []string{"SENT BACK", "TIMEOUT", "TOTAL", "Hit their time limit: 1", runID.String(), "#42", "1h0m0s", "Long [31m title"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
}

func TestRunReportsRefuseWrongFlags(t *testing.T) {
	env := (&reportAPI{}).server(t)
	for _, args := range [][]string{
		{"runs", "activity", "--range", "1y"},
		{"runs", "activity", "--by", "model"},
		{"runs", "endings", "--range", "2h"},
		{"runs", "endings", "--by", "runner"},
	} {
		if res := run(t, env, "", args...); res.code != 2 {
			t.Errorf("%v: code %d, %s", args, res.code, res.errOut)
		}
	}
}
