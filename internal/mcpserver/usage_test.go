// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestUsageTools(t *testing.T) {
	var calls []string
	lines := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/usage/summary" {
			_, _ = io.WriteString(w, "null")
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/budgets":
			_, _ = io.WriteString(w, `[]`)
		case "/v1/scheduler":
			_, _ = io.WriteString(w, `{"paused":true,"running_tasks":1,"waiting":0,"agent_types":[],"limit_pauses":[],"budget_stops":[]}`)
		default:
			zero := `"run_seconds":0,"input_tokens":0,"output_tokens":0,"cache_read_tokens":0,"cache_creation_tokens":0,"requests":0,"costed_requests":0,"estimated_requests":0`
			row := func(day, key string, input string) string {
				return `{"day":"` + day + `","key":` + key + `,"label":` + key + `,"family":null,"merged_pull_requests":null,"runs":1,"cost_usd":0,
					"run_seconds":0,"input_tokens":` + input + `,"output_tokens":0,"cache_read_tokens":0,"cache_creation_tokens":0,"requests":0,"costed_requests":0,"estimated_requests":` + input + `}`
			}
			rows, groups := row("2026-12-01", "null", "0"), ""
			// What a report without by has beside the rows.
			rest := `,"previous":{"from":"2026-11-29","to":"2026-11-30","totals":{"runs":1,"cache_share":0}},
				"averages":{"tokens_per_run":2},"failed_or_repeated":{"runs":1,"cost_usd":0.5,"cost_share":0.25}`
			group := func(key, runs, input string) string {
				return `{"key":` + key + `,"label":` + key + `,"family":null,"merged_pull_requests":null,"runs":` + runs + `,"cost_usd":0,"input_tokens":` + input + `,"estimated_requests":` + input + `}`
			}
			if r.URL.Query().Get("group_by") != "" {
				rows = row("2026-12-01", `"a"`, "1") + "," + row("2026-12-02", `"a"`, "2") + "," + row("2026-12-02", `"b"`, "9") + "," + row("2026-12-02", `""`, "0")
				groups, rest = group(`"b"`, "1", "9")+","+group(`"a"`, "2", "3")+","+group(`""`, "1", "0"), ""
			}
			_, _ = io.WriteString(w, `{"approximate":true,"from":"2026-12-01","to":"2026-12-02","group_by":null,"merged_pull_requests":0,`+lines+`
				"rows":[`+rows+`],"groups":[`+groups+`],"totals":{"runs":4,"cost_usd":0,"cache_share":0.5,"split_requests":2,"cache_saved_usd":-0.25,`+zero+`}`+rest+`}`)
		}
	}))
	t.Cleanup(srv.Close)
	s := connectTo(t, srv.URL)

	check := func(tool string, args map[string]any, want string) {
		t.Helper()
		res := callTool(t, s, tool, args)
		if got := res.Content[0].(*mcp.TextContent).Text; res.IsError || got != want {
			t.Errorf("%s %v:\n got %s\nwant %s", tool, args, got, want)
		}
	}
	// Without by the answer also holds the numbers of the whole range.
	whole := callTool(t, s, "usage", map[string]any{}).Content[0].(*mcp.TextContent).Text
	for _, want := range []string{
		`"rows":[{"day":"2026-12-01","runs":1,"cost_usd":0}],"previous":{"from":"2026-11-29","to":"2026-11-30","totals":{`, `"cache_share":0,`,
		`"averages":{"cost_usd_per_merged_pull_request":null,"cost_usd_per_run":null,"tokens_per_merged_pull_request":null,"tokens_per_run":2}`,
		`"failed_or_repeated":{"cost_share":0.25,"cost_usd":0.5,"runs":1}`,
	} {
		if !strings.Contains(whole, want) {
			t.Errorf("usage lacks %s:\n%s", want, whole)
		}
	}
	check("usage", map[string]any{"by": "task", "limit": 2, "from": "2026-12-01", "account": "team"},
		`{"from":"2026-12-01","to":"2026-12-02","by":"task","totals":{"runs":4,"cost_usd":0,"cache_share":0.5,"split_requests":2,"cache_saved_usd":-0.25},"merged_pull_requests":0,`+
			`"rows":[{"key":"b","label":"b","runs":1,"cost_usd":0,"input_tokens":9,"estimated_requests":9},{"key":"a","label":"a","runs":2,"cost_usd":0,"input_tokens":3,"estimated_requests":3}],"more":1}`)
	// The group of runs without a task keeps its empty key and label.
	check("usage", map[string]any{"by": "task"},
		`{"from":"2026-12-01","to":"2026-12-02","by":"task","totals":{"runs":4,"cost_usd":0,"cache_share":0.5,"split_requests":2,"cache_saved_usd":-0.25},"merged_pull_requests":0,`+
			`"rows":[{"key":"b","label":"b","runs":1,"cost_usd":0,"input_tokens":9,"estimated_requests":9},{"key":"a","label":"a","runs":2,"cost_usd":0,"input_tokens":3,"estimated_requests":3},{"key":"","label":"","runs":1,"cost_usd":0}]}`)
	lines = `"merged_changes":{"tasks":1,"lines_added":4,"lines_removed":1,"tokens":50},`
	merged := callTool(t, s, "usage", map[string]any{}).Content[0].(*mcp.TextContent).Text
	if want := `"merged_pull_requests":0,"merged_changes":{"lines_added":4,"lines_removed":1,"tasks":1,"tokens":50},"rows":[`; !strings.Contains(merged, want) {
		t.Errorf("usage lacks %s:\n%s", want, merged)
	}
	calls = calls[:len(calls)-1]
	lines = ""
	check("budgets", map[string]any{}, `[]`)
	check("scheduler", map[string]any{}, `{"agent_types":[],"budget_stops":[],"limit_pauses":[],"paused":true,"running_tasks":1,"waiting":0}`)
	want := []string{"GET /v1/usage?", "GET /v1/usage?account=team&from=2026-12-01&group_by=task", "GET /v1/usage?group_by=task", "GET /v1/budgets?", "GET /v1/scheduler?"}
	if !slices.Equal(calls, want) {
		t.Errorf("calls: %v", calls)
	}
	for _, args := range []map[string]any{{"by": "runner"}, {"limit": -1}} {
		if res := callTool(t, s, "usage", args); !res.IsError {
			t.Errorf("usage %v: no error", args)
		}
	}
}

func TestUsageSeriesAndTaskUsageTools(t *testing.T) {
	const id = "0192f0a0-0000-7000-8000-000000000042"
	var calls []string
	zero := `"run_seconds":0,"input_tokens":0,"output_tokens":0,"cache_read_tokens":0,"cache_creation_tokens":0,"requests":0,"costed_requests":0`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/usage/summary" {
			_, _ = io.WriteString(w, "null")
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/usage/series":
			point := func(start, key, merged, estimated string) string {
				return `{"start":"` + start + `","key":` + key + `,"label":` + key + `,"family":null,"merged_pull_requests":` + merged + `,"runs":1,"cost_usd":0,` + zero + `,"estimated_requests":` + estimated + `}`
			}
			groups := ""
			if r.URL.Query().Has("group_by") {
				group := func(key string) string {
					return `{"key":"` + key + `","label":"` + key + `","family":null,"merged_pull_requests":null,"runs":1,"cost_usd":0,` + zero + `,"estimated_requests":0}`
				}
				groups = group("b") + "," + group("a") + "," + group("c")
			}
			_, _ = io.WriteString(w, `{"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","bucket":"1h","group_by":null,"merged_pull_requests":2,"groups":[`+groups+`],`+
				`"merged_changes":{"tasks":1,"lines_added":4,"lines_removed":1,"tokens":50},"points":[`+
				point("2026-12-01T01:00:00Z", `"a"`, "null", "0")+","+point("2026-12-01T02:00:00Z", `"b"`, `2,"merged_changes":{"tasks":1,"lines_added":4,"lines_removed":1,"tokens":50}`, "5")+","+point("2026-12-01T03:00:00Z", `""`, "0", "0")+
				`],"totals":{"runs":3,"cost_usd":0,`+zero+`}}`)
		case "/v1/tasks/" + id:
			_, _ = io.WriteString(w, `{"id":"`+id+`","number":42}`)
		case "/v1/tasks/" + id + "/usage":
			_, _ = io.WriteString(w, `{"limits_effective":{"tokens":7,"used_tokens":7},"steps":[{"step_key":"plan","step_name":"Plan","live_runs":0,"sums":{"runs":1,"cost_usd":0.5,`+zero+`}},
				{"step_key":"implement","step_name":"Implement","live_runs":1,"sums":{"runs":0,"cost_usd":0,`+zero+`}}],"total":{"runs":1,"cost_usd":0.5,`+zero+`}}`)
		}
	}))
	t.Cleanup(srv.Close)
	s := connectTo(t, srv.URL)

	check := func(tool string, args map[string]any, want string) {
		t.Helper()
		res := callTool(t, s, tool, args)
		if got := res.Content[0].(*mcp.TextContent).Text; res.IsError || got != want {
			t.Errorf("%s %v:\n got %s\nwant %s", tool, args, got, want)
		}
	}
	window := map[string]any{"from": "2026-12-01T00:00:00Z", "to": "2026-12-02T00:00:00Z"}
	const head = `{"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","bucket":"1h",`
	const changes = `"merged_changes":{"lines_added":4,"lines_removed":1,"tasks":1,"tokens":50}`
	const totals = `"totals":{"runs":3,"cost_usd":0},"merged_pull_requests":2,` + changes + `,`
	const b = `{"start":"2026-12-01T02:00:00Z","key":"b","label":"b","runs":1,"cost_usd":0,"estimated_requests":5,"merged_pull_requests":2,` + changes + `}`
	const empty = `{"start":"2026-12-01T03:00:00Z","key":"","label":"","runs":1,"cost_usd":0}`
	check("usage_series", window, head+totals+`"points":[{"start":"2026-12-01T01:00:00Z","runs":1,"cost_usd":0},`+
		`{"start":"2026-12-01T02:00:00Z","runs":1,"cost_usd":0,"estimated_requests":5,"merged_pull_requests":2,`+changes+`},{"start":"2026-12-01T03:00:00Z","runs":1,"cost_usd":0}]}`)
	// The newest points stay, in the order of time, and an empty key stays with by.
	// The limit cuts the groups too, and the answer says how many.
	check("usage_series", map[string]any{"from": window["from"], "to": window["to"], "by": "task", "limit": 2},
		head+`"by":"task",`+totals+`"points":[`+b+`,`+empty+`],"more":1,`+
			`"groups":[{"key":"b","label":"b","runs":1,"cost_usd":0},{"key":"a","label":"a","runs":1,"cost_usd":0}],"more_groups":1}`)
	check("task_usage", map[string]any{"ref": id},
		`{"limits_effective":{"cost_usd":null,"run_seconds":null,"runs":null,"tokens":7,"used_cost_usd":0,"used_run_seconds":0,"used_runs":0,"used_tokens":7},"total":{"runs":1,"cost_usd":0.5},"steps":[{"step_key":"plan","step_name":"Plan","runs":1,"cost_usd":0.5},`+
			`{"step_key":"implement","step_name":"Implement","live_runs":1,"runs":0,"cost_usd":0}]}`)

	const query = "GET /v1/usage/series?from=2026-12-01T00%3A00%3A00Z"
	want := []string{
		query + "&to=2026-12-02T00%3A00%3A00Z",
		query + "&group_by=task&to=2026-12-02T00%3A00%3A00Z",
		"GET /v1/tasks/" + id + "?", "GET /v1/tasks/" + id + "/usage?",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("calls: %v", calls)
	}
	calls = nil
	for _, args := range []map[string]any{{"by": "runner"}, {"bucket": "2h"}, {"limit": -1}} {
		if res := callTool(t, s, "usage_series", args); !res.IsError {
			t.Errorf("usage_series %v: no error", args)
		}
	}
	if len(calls) != 0 {
		t.Errorf("a refused call reaches the server: %v", calls)
	}
}

func TestUsageExternalTool(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/usage" {
			_, _ = io.WriteString(w, `{"from":"2026-12-01","to":"2026-12-02","rows":[],"groups":[],"totals":{},"merged_changes":{"tasks":0}}`)
			return
		}
		row := `{"name":"laptop","account":"team","model":"m","sessions":1,"input_tokens":1,"last_request_at":"2026-12-01T10:00:00Z"}`
		_, _ = io.WriteString(w, `{"from":"2026-12-01","to":"2026-12-02","rows":[`+row+`,`+row+`],"totals":{"sessions":2}}`)
	}))
	t.Cleanup(srv.Close)
	s := connectTo(t, srv.URL)

	res := callTool(t, s, "usage_external", map[string]any{"account": "team", "limit": 1, "from": "2026-12-01"})
	got := res.Content[0].(*mcp.TextContent).Text
	if res.IsError || strings.Count(got, `"laptop"`) != 1 || !strings.Contains(got, `"more":1`) {
		t.Errorf("usage_external: %s", got)
	}
	callTool(t, s, "usage", map[string]any{"sessions": "external"})
	want := []string{"/v1/usage/external?account=team&from=2026-12-01", "/v1/usage?sessions=external"}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if res := callTool(t, s, "usage", map[string]any{"sessions": "mine"}); !res.IsError {
		t.Error("unknown sessions: no error")
	}
}

func TestUsageSummaryTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/usage":
			_, _ = io.WriteString(w, `{"from":"2026-12-01","to":"2026-12-01"}`)
		case "/v1/usage/summary":
			if r.URL.Query().Get("step") != "review" || r.URL.Query().Get("to") != "2026-12-02T00:00:00Z" {
				t.Error("wrong summary selection")
			}
			_, _ = io.WriteString(w, `{"merges":{"current":{"average":350}},"tasks":{"current":{"average":0}}}`)
		default:
			t.Error("unexpected request")
		}
	}))
	t.Cleanup(srv.Close)
	result := callTool(t, connectTo(t, srv.URL), "usage", map[string]any{"step": "review"})
	got := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(got, `"average":350`) || !strings.Contains(got, `"average":0`) {
		t.Errorf("summary %s", got)
	}
}
