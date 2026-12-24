// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestUsageTools(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/budgets":
			_, _ = io.WriteString(w, `[]`)
		case "/v1/scheduler":
			_, _ = io.WriteString(w, `{"paused":true,"running_tasks":1,"waiting":0,"agent_types":[],"limit_pauses":[],"budget_stops":[]}`)
		default:
			zero := `"run_seconds":0,"input_tokens":0,"output_tokens":0,"cache_read_tokens":0,"cache_creation_tokens":0,"requests":0,"costed_requests":0`
			row := func(day, key string, input string) string {
				return `{"day":"` + day + `","key":` + key + `,"label":` + key + `,"family":null,"merged_pull_requests":null,"runs":1,"cost_usd":0,
					"run_seconds":0,"input_tokens":` + input + `,"output_tokens":0,"cache_read_tokens":0,"cache_creation_tokens":0,"requests":0,"costed_requests":0}`
			}
			rows := row("2026-12-01", "null", "0")
			if r.URL.Query().Get("group_by") != "" {
				rows = row("2026-12-01", `"a"`, "1") + "," + row("2026-12-02", `"a"`, "2") + "," + row("2026-12-02", `"b"`, "9") + "," + row("2026-12-02", `""`, "0")
			}
			_, _ = io.WriteString(w, `{"approximate":true,"from":"2026-12-01","to":"2026-12-02","group_by":null,"merged_pull_requests":0,
				"rows":[`+rows+`],"totals":{"runs":4,"cost_usd":0,`+zero+`}}`)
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
	check("usage", map[string]any{},
		`{"from":"2026-12-01","to":"2026-12-02","totals":{"runs":4,"cost_usd":0},"merged_pull_requests":0,"rows":[{"day":"2026-12-01","runs":1,"cost_usd":0}]}`)
	check("usage", map[string]any{"by": "task", "limit": 2, "from": "2026-12-01", "account": "team"},
		`{"from":"2026-12-01","to":"2026-12-02","by":"task","totals":{"runs":4,"cost_usd":0},"merged_pull_requests":0,`+
			`"rows":[{"key":"b","label":"b","runs":1,"cost_usd":0,"input_tokens":9},{"key":"a","label":"a","runs":2,"cost_usd":0,"input_tokens":3}],"more":1}`)
	// The group of runs without a task keeps its empty key and label.
	check("usage", map[string]any{"by": "task"},
		`{"from":"2026-12-01","to":"2026-12-02","by":"task","totals":{"runs":4,"cost_usd":0},"merged_pull_requests":0,`+
			`"rows":[{"key":"b","label":"b","runs":1,"cost_usd":0,"input_tokens":9},{"key":"a","label":"a","runs":2,"cost_usd":0,"input_tokens":3},{"key":"","label":"","runs":1,"cost_usd":0}]}`)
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
