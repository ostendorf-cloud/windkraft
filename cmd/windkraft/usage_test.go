// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const usageNumbers = `"runs":2,"run_seconds":90,"input_tokens":100,"output_tokens":20,"cache_read_tokens":30,"cache_creation_tokens":4,"cost_usd":1.5,"cache_share":0.224,"split_requests":0,"cost_by_kind":null,"cache_saved_usd":null`

// usageAPI answers the usage with one day, without or with a group.
func usageAPI(t *testing.T, costed, estimated int, budgets string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/usage/summary" {
			_, _ = io.WriteString(w, "null")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/budgets" {
			_, _ = io.WriteString(w, budgets)
			return
		}
		group, key := "null", `"key":null,"label":null`
		if r.URL.Query().Has("group_by") {
			group, key = `"model"`, `"key":"m","label":"opus\u001b[2J"`
		}
		sums := usageNumbers + `,"requests":10,"estimated_requests":` + strconv.Itoa(estimated) + `,"costed_requests":` + strconv.Itoa(costed)
		row := `{"day":"2026-12-01",` + key + `,"family":null,"merged_pull_requests":null,` + sums + `}`
		groups, rest := `[]`, `,"previous":null,"averages":null,"failed_or_repeated":null`
		if group != "null" {
			row += `,{"day":"2026-12-02",` + key + `,"family":null,"merged_pull_requests":null,` + sums + `},
				{"day":"2026-12-02","key":"","label":"","family":null,"merged_pull_requests":null,` + usageNumbers + `,"requests":0,"costed_requests":0,"estimated_requests":0}`
			// The server adds the two days of the model up.
			groups = `[{"key":"m","label":"opus\u001b[2J","family":null,"merged_pull_requests":null,"runs":4,"run_seconds":180,"input_tokens":200,
				"output_tokens":40,"cache_read_tokens":60,"cache_creation_tokens":8,"cost_usd":3,"cache_share":0.224,"requests":20,"costed_requests":14},
				{"key":"","label":"","family":null,"merged_pull_requests":null,` + usageNumbers + `,"requests":0,"costed_requests":0,"estimated_requests":0}]`
		} else {
			rest = `,"previous":{"from":"2026-11-29","to":"2026-11-30","totals":{"cache_share":0.1}},
				"averages":{"tokens_per_run":77,"cost_usd_per_run":0.75,"tokens_per_merged_pull_request":51.3,"cost_usd_per_merged_pull_request":0.5},
				"failed_or_repeated":{"runs":1,"cost_usd":0.3,"cost_share":0.2}`
		}
		_, _ = io.WriteString(w, `{"approximate":true,"from":"2026-12-01","to":"2026-12-02","group_by":`+group+`,"merged_pull_requests":3,
			"merged_changes":{"tasks":2,"lines_added":30,"lines_removed":10,"tokens":4000},
			"rows":[`+row+`],"groups":`+groups+`,"totals":{`+sums+`}`+rest+`}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUsage(t *testing.T) {
	const budgets = `[{"account":"team","daily_usd":null,"monthly_usd":200,"spent_today_usd":3.2,"spent_usd":42.5,"exceeded":true,
		"day_start":"2026-12-02T00:00:00Z","period_start":"2026-12-01T00:00:00Z"}]`
	srv := usageAPI(t, 7, 4, budgets)
	line := func(out, first string) string {
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 1 && f[0] == first {
				return strings.Join(f[1:], " ")
			}
		}
		return ""
	}

	res := run(t, envFor(srv), "", "usage")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	if !strings.HasPrefix(res.out, "Usage from 2026-12-01 to 2026-12-02 (UTC days)\n") {
		t.Errorf("range:\n%s", res.out)
	}
	for first, want := range map[string]string{
		"DAY":        "RUNS RUN TIME INPUT OUTPUT CACHE READ CACHE WRITE CACHED COST USD",
		"2026-12-01": "2 1m30s 100 20 30 4 22.4% 1.50",
		"TOTAL":      "2 1m30s 100 20 30 4 22.4% 1.50",
		"team":       "3.20 - 42.50 200.00 yes",
	} {
		if got := line(res.out, first); got != want {
			t.Errorf("%s: %q, want %q:\n%s", first, got, want, res.out)
		}
	}
	for _, want := range []string{"Merged pull requests: 3", "Merged tasks with line counts: 2, 30 lines added, 10 removed, 4000 tokens", "Tokens per changed line: 100", "estimate at list price", "3 of 10 requests have no cost", "Windkraft estimated the cost of 4 of 10 requests"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}

	wantNotes(t, res.out,
		"From the cache: 22.4% of the input, period before 10.0% (+12.4 percentage points).",
		"Saved by the cache: unknown, no request has a cost by kind.",
		"Per run: 77 tokens, $0.75.",
		"Period usage per merged pull request: 51 tokens, $0.50.",
		"Failed or repeated runs: 1, $0.30 (20.0% of the cost).")

	res = run(t, envFor(srv), "", "usage", "--by", "model")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	// The control character of the label is replaced, and the two days are one row.
	for first, want := range map[string]string{
		"opus": "[2J 4 3m0s 200 40 60 8 22.4% 3.00",
		"-":    "2 1m30s 100 20 30 4 22.4% 1.50",
	} {
		if got := line(res.out, first); got != want {
			t.Errorf("%s: %q, want %q:\n%s", first, got, want, res.out)
		}
	}
	// With --by the saving stays, and only the numbers of the whole range go.
	wantNotes(t, res.out, "From the cache: 22.4% of the input.", "Saved by the cache: unknown, no request has a cost by kind.")
	if strings.Contains(res.out, "Per run") || strings.Contains(res.out, "Failed or repeated") || strings.Contains(res.out, "period before") {
		t.Errorf("grouped shows numbers of the whole range:\n%s", res.out)
	}
	if strings.ContainsRune(res.out, 0x1b) || !strings.Contains(res.out, "MODEL") {
		t.Errorf("grouped:\n%q", res.out)
	}

	res = run(t, envFor(srv), "", "usage", "--by", "model", "-o", "json")
	var got struct {
		Usage struct {
			Rows []map[string]any `json:"rows"`
		} `json:"usage"`
		Budgets []map[string]any `json:"budgets"`
	}
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || len(got.Usage.Rows) != 3 || got.Usage.Rows[0]["day"] != "2026-12-01" || len(got.Budgets) != 1 {
		t.Errorf("json: %v\n%s", err, res.out)
	}

	for _, args := range [][]string{{"usage", "--by", "runner"}, {"usage", "--from", "yesterday"}, {"usage", "--to", "1.12."}} {
		if res := run(t, envFor(srv), "", args...); res.code != 2 {
			t.Errorf("%v: code %d, %s", args, res.code, res.errOut)
		}
	}
}

func TestUsageWithoutBudgets(t *testing.T) {
	// One request without a price already makes the cost incomplete.
	srv := usageAPI(t, 9, 0, `[]`)
	res := run(t, envFor(srv), "", "usage")
	if res.code != 0 || !strings.Contains(res.out, "No budgets.") || !strings.Contains(res.out, "1 of 10 requests") || strings.Contains(res.out, "Windkraft estimated") {
		t.Errorf("%d %s%s", res.code, res.out, res.errOut)
	}
	res = run(t, envFor(srv), "", "usage", "-o", "json")
	if !strings.Contains(res.out, `"budgets": []`) {
		t.Errorf("json: %s", res.out)
	}
}

// seriesAPI answers the usage over time and the usage of task 42.
func seriesAPI(t *testing.T) *httptest.Server {
	t.Helper()
	const id = "0192f0a0-0000-7000-8000-000000000042"
	sums := usageNumbers + `,"requests":10,"costed_requests":7,"estimated_requests":4`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/usage/summary" {
			_, _ = io.WriteString(w, "null")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/usage/series":
			group, first, second := "null", `"key":null,"label":null`, `"key":null,"label":null`
			if r.URL.Query().Has("group_by") {
				group, first, second = `"model"`, `"key":"m","label":"opus\u001b[2J"`, `"key":"","label":""`
			}
			point := func(start, key string) string {
				return `{"start":"` + start + `",` + key + `,"family":null,"merged_pull_requests":null,` + sums + `}`
			}
			_, _ = io.WriteString(w, `{"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","bucket":"1h","group_by":`+group+`,"merged_pull_requests":3,
				"merged_changes":{"tasks":2,"lines_added":30,"lines_removed":10,"tokens":4000},
				"points":[`+point("2026-12-01T05:00:00Z", first)+`,`+point("2026-12-01T06:00:00Z", second)+`],"totals":{`+sums+`}}`)
		case "/v1/tasks":
			_, _ = io.WriteString(w, `{"items":[{"id":"`+id+`","number":42}]}`)
		case "/v1/tasks/" + id:
			_, _ = io.WriteString(w, `{"id":"`+id+`","number":42}`)
		case "/v1/tasks/" + id + "/usage":
			_, _ = io.WriteString(w, `{"steps":[{"step_key":"plan","step_name":"Plan","live_runs":0,"sums":{`+sums+`}},
				{"step_key":"implement","step_name":"","live_runs":1,"sums":{`+sums+`}}],"total":{`+sums+`}}`)
		default:
			t.Errorf("unexpected call %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// wantLines compares whole lines without the padding of the columns.
func wantLines(t *testing.T, out string, want ...string) {
	t.Helper()
	var got []string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		got = append(got, strings.Join(strings.Fields(l), " "))
	}
	if !slices.Equal(got, want) {
		t.Errorf("lines\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestUsageSeries(t *testing.T) {
	srv := seriesAPI(t)
	const head = "RUNS RUN TIME INPUT OUTPUT CACHE READ CACHE WRITE CACHED COST USD"
	const n = " 2 1m30s 100 20 30 4 22.4% 1.50"
	notes := []string{
		"", "Merged pull requests: 3",
		"Merged tasks with line counts: 2, 30 lines added, 10 removed, 4000 tokens",
		"Tokens per changed line: 100 (generated files included, work without a merge is not in it)",
		"The cost is an estimate at list price.", "The cost is incomplete: 3 of 10 requests have no cost.",
		"Windkraft estimated the cost of 4 of 10 requests, because the agent reported none.",
		"From the cache: 22.4% of the input.", "Saved by the cache: unknown, no request has a cost by kind.",
	}
	title := "Usage from 2026-12-01 00:00 to 2026-12-02 00:00 in buckets of 1h (UTC)"

	res := run(t, envFor(srv), "", "usage", "series")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	wantLines(t, res.out, append([]string{title, "START " + head, "2026-12-01 05:00" + n, "2026-12-01 06:00" + n, "TOTAL" + n}, notes...)...)

	res = run(t, envFor(srv), "", "usage", "series", "--by", "model")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	// The control character of a label is replaced, and an empty label is a dash.
	wantLines(t, res.out, append([]string{title, "START MODEL " + head, "2026-12-01 05:00 opus [2J" + n, "2026-12-01 06:00 -" + n, "TOTAL" + n}, notes...)...)

	res = run(t, envFor(srv), "", "usage", "series", "-o", "json")
	var got struct {
		Bucket string           `json:"bucket"`
		Points []map[string]any `json:"points"`
	}
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || got.Bucket != "1h" || len(got.Points) != 2 {
		t.Errorf("json: %v\n%s", err, res.out)
	}

	for _, flag := range [][]string{{"--by", "runner"}, {"--bucket", "2h"}, {"--from", "2026-12-01"}, {"--to", "now"}} {
		if res := run(t, envFor(srv), "", append([]string{"usage", "series"}, flag...)...); res.code != 2 {
			t.Errorf("%v: code %d, %s", flag, res.code, res.errOut)
		}
	}
}

func TestTasksUsage(t *testing.T) {
	srv := seriesAPI(t)
	const n = " 2 1m30s 100 20 30 4 22.4% 1.50"

	res := run(t, envFor(srv), "", "tasks", "usage", "42")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	wantLines(t, res.out, "Usage of task #42", "STEP RUNS RUN TIME INPUT OUTPUT CACHE READ CACHE WRITE CACHED COST USD RUNNING",
		"Plan"+n+" 0", "implement"+n+" 1", "TOTAL"+n+" 1", "",
		"The cost is an estimate at list price.", "The cost is incomplete: 3 of 10 requests have no cost.",
		"Windkraft estimated the cost of 4 of 10 requests, because the agent reported none.")

	res = run(t, envFor(srv), "", "tasks", "usage", "42", "-o", "json")
	var got struct {
		Steps []map[string]any `json:"steps"`
		Total map[string]any   `json:"total"`
	}
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || len(got.Steps) != 2 || got.Total["runs"] != 2.0 {
		t.Errorf("json: %v\n%s", err, res.out)
	}
}

func wantNotes(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w+"\n") {
			t.Errorf("output lacks the line %q:\n%s", w, out)
		}
	}
}

// The notes about the cache say what is unknown and what is not split, and show
// no change without a share before.
func TestUsageCacheNotes(t *testing.T) {
	t.Parallel()
	part := func(usd, share float64) gen.UsageCostPart { return gen.UsageCostPart{CostUsd: usd, Share: &share} }
	share, above, saved, small, loss := 0.5, 0.5004, -0.25, 0.000097, -0.000097
	for name, tt := range map[string]struct {
		numbers rangeNumbers
		want    string
	}{
		"a saving below zero, some requests not split, no share before": {
			rangeNumbers{
				totals: gen.UsageSums{
					CacheShare: &share, CacheSavedUsd: &saved, Requests: 5, SplitRequests: 3,
					CostByKind: &gen.UsageCostByKind{Input: part(1, 0.25), Output: part(1, 0.25), CacheRead: part(0.5, 0.125), CacheWrite: part(0.5, 0.125), NotSplit: part(1, 0.25)},
				},
				previous: &gen.UsageSums{},
			},
			"From the cache: 50.0% of the input.\n" +
				"The cache cost $0.25 more than it saved (an estimate).\n" +
				"2 of 5 requests are not in the saving and the cost by kind.\n" +
				"Cost by kind: input $1.00 (25.0%), output $1.00 (25.0%), cache read $0.50 (12.5%), cache write $0.50 (12.5%), not split $1.00 (25.0%).\n",
		},
		"a saving of less than half a cent": {
			rangeNumbers{totals: gen.UsageSums{CacheShare: &share, CacheSavedUsd: &small}},
			"From the cache: 50.0% of the input.\nSaved by the cache: $0.0001 (an estimate).\n",
		},
		"a loss of less than half a cent": {
			rangeNumbers{totals: gen.UsageSums{CacheShare: &share, CacheSavedUsd: &loss}},
			"From the cache: 50.0% of the input.\nThe cache cost $0.0001 more than it saved (an estimate).\n",
		},
		"a fall that rounds to zero": {
			rangeNumbers{totals: gen.UsageSums{CacheShare: &share}, previous: &gen.UsageSums{CacheShare: &above}},
			"From the cache: 50.0% of the input, period before 50.0% (unchanged).\nSaved by the cache: unknown, no request has a cost by kind.\n",
		},
		"nothing": {
			rangeNumbers{},
			"From the cache: unknown, no input tokens.\nSaved by the cache: unknown, no request has a cost by kind.\n",
		},
	} {
		var out strings.Builder
		(&app{stdout: &out}).cacheNotes(tt.numbers)
		if out.String() != tt.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, out.String(), tt.want)
		}
	}
}

func TestUsageSummaryOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/usage":
			_, _ = io.WriteString(w, `{"from":"2026-12-01","to":"2026-12-01"}`)
		case "/v1/usage/summary":
			if r.URL.Query().Get("provider") != "team/claude" {
				t.Error("wrong provider")
			}
			_, _ = io.WriteString(w, `{"reading":[{"group":"git","commands":1,"measured":0,"runs":1,"partial":1},{"group":"files","commands":1,"measured":1,"runs":1}],"merges":{"current":{"average":350}},"tasks":{"current":{"average":0}}}`)
		case "/v1/budgets":
			_, _ = io.WriteString(w, "[]")
		default:
			t.Error("unexpected request")
		}
	}))
	t.Cleanup(srv.Close)
	res := run(t, envFor(srv), "", "usage", "--provider", "team/claude")
	if !strings.Contains(res.out, "git: output unknown") || !strings.Contains(res.out, "files: 0 bytes") || res.code != 0 || !strings.HasPrefix(res.out, "Through each completed task: 0 tokens") || !strings.Contains(res.out, "Through each merged pull request: 350 tokens") {
		t.Errorf("summary %s %s", res.out, res.errOut)
	}
}
