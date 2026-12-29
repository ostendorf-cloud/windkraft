// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// statisticsAPI answers the statistics with one group and records the calls.
type statisticsAPI struct {
	mu    sync.Mutex
	calls []string
}

func (s *statisticsAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.calls = append(s.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(body))
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/v1/runs/statistics/tasks" {
		_, _ = io.WriteString(w, `{"total":3,"tasks":1,"items":[{"id":"`+task42.String()+`","number":42,"title":"Sell it","state":"done",
			"project_id":"`+task42.String()+`","project_name":"shop","count":3,"last_at":"2026-12-22T10:00:00Z"}]}`)
		return
	}
	numbers := `"automatic_returns":4,"returns":{"total":2,"finding":1,"red_check":0,"conflict":1,"other":0,"not_recorded":0},
		"first_pass":{"cases":12,"passed":9,"share":0.75},"runs":20,"runs_with_usage":4,"failed_runs":1,"failed_share":0.05,
		"repeated":{"total":{"runs":2,"run_seconds":90,"run_seconds_share":null,"runs_with_usage":1,"cost_usd":1.5,"cost_share":null},
		"another_round":{"runs":1,"run_seconds":30,"run_seconds_share":null,"runs_with_usage":1,"cost_usd":1.5,"cost_share":null},
		"after_failure":{"runs":1,"run_seconds":60,"run_seconds_share":null,"runs_with_usage":0,"cost_usd":0,"cost_share":null}}`
	_, _ = io.WriteString(w, `{"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","group_by":"model",
		"totals":{`+numbers+`,"rounds":{"tasks":3,"first_pass":1,"first_pass_share":null,"median":null,"slowest_tenth":null}},
		"groups":[{"key":"@none","label":"",`+numbers+`,"rounds":null}],
		"failures":{"by_reason":[{"reason":"timeout","runs":1}],"by_runner":[{"runner_id":"`+task42.String()+`","name":"alpha","runs":1}]},
		"checks":[{"name":"build","failed":2,"passed_on_repeat":1}],"findings":null}`)
}

func TestRunsStatistics(t *testing.T) {
	api := &statisticsAPI{}
	srv := httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(srv.Close)

	res := run(t, envFor(srv), "", "runs", "statistics", "--range", "30d", "--by", "model")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	for _, want := range []string{
		"Automatic returns before review: 4", "Default model", "ALL RETURNS", "CONFLICT", "75%", "SLOWEST TENTH", "1m30s", "1 of 2", "timeout", "alpha", "build",
		"Not shown with --account or --runner",
	} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	// Run time and cost are split, each part with its own count of runs that reported usage.
	lines := map[string]string{}
	for _, line := range strings.Split(res.out, "\n") {
		if f := strings.Fields(line); len(f) == 11 && f[0] == "TOTAL" {
			lines[strings.Join(f[1:3], " ")] = strings.Join(f[3:], " ")
		}
	}
	for part, want := range map[string]string{
		"all repeats":   "2 1m30s - 1.50 - 1 of 2",
		"after failure": "1 1m0s - 0.00 - 0 of 1",
		"another round": "1 30s - 1.50 - 1 of 1",
	} {
		if lines[part] != want {
			t.Errorf("%s: %q, want %q:\n%s", part, lines[part], want, res.out)
		}
	}
	res = run(t, envFor(srv), "", "runs", "statistics", "--tasks", "returned", "--reason", "conflict", "--key", "@none")
	if res.code != 0 || !strings.Contains(res.out, "#42") || !strings.Contains(res.out, "Total 3 in 1 tasks, 1 listed") {
		t.Errorf("list: %d %s%s", res.code, res.out, res.errOut)
	}
	last := api.calls[len(api.calls)-1]
	for _, want := range []string{"/v1/runs/statistics/tasks?", "metric=returned", "reason=conflict", "key=%40none", "group_by=step"} {
		if !strings.Contains(last, want) {
			t.Errorf("call lacks %q: %s", want, last)
		}
	}
	if strings.Contains(last, "bucket") {
		t.Errorf("the statistics have no buckets: %s", last)
	}
	for _, args := range [][]string{
		{"runs", "statistics", "--by", "runner"},
		{"runs", "statistics", "--tasks", "nothing"},
		{"runs", "statistics", "--reason", "conflict"},
		{"tasks", "cancel", "42", "--reason", "boring"},
		{"tasks", "respond", "42", "--reject", "--cancel-reason", "boring"},
	} {
		if res := run(t, envFor(srv), "", args...); res.code != 2 {
			t.Errorf("%v: code %d, %s", args, res.code, res.errOut)
		}
	}
}
