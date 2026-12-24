// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const usageNumbers = `"runs":2,"run_seconds":90,"input_tokens":100,"output_tokens":20,"cache_read_tokens":30,"cache_creation_tokens":4,"cost_usd":1.5`

// usageAPI answers the usage with one day, without or with a group.
func usageAPI(t *testing.T, costed int, budgets string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/budgets" {
			_, _ = io.WriteString(w, budgets)
			return
		}
		group, key := "null", `"key":null,"label":null`
		if r.URL.Query().Has("group_by") {
			group, key = `"model"`, `"key":"m","label":"opus\u001b[2J"`
		}
		sums := usageNumbers + `,"requests":10,"costed_requests":` + strconv.Itoa(costed)
		row := `{"day":"2026-12-01",` + key + `,"family":null,"merged_pull_requests":null,` + sums + `}`
		if group != "null" {
			row += `,{"day":"2026-12-02",` + key + `,"family":null,"merged_pull_requests":null,` + sums + `},
				{"day":"2026-12-02","key":"","label":"","family":null,"merged_pull_requests":null,` + usageNumbers + `,"requests":0,"costed_requests":0}`
		}
		_, _ = io.WriteString(w, `{"approximate":true,"from":"2026-12-01","to":"2026-12-02","group_by":`+group+`,"merged_pull_requests":3,
			"rows":[`+row+`],"totals":{`+sums+`}}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUsage(t *testing.T) {
	const budgets = `[{"account":"team","daily_usd":null,"monthly_usd":200,"spent_today_usd":3.2,"spent_usd":42.5,"exceeded":true,
		"day_start":"2026-12-02T00:00:00Z","period_start":"2026-12-01T00:00:00Z"}]`
	srv := usageAPI(t, 7, budgets)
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
		"DAY":        "RUNS RUN TIME INPUT OUTPUT CACHE READ CACHE WRITE COST USD",
		"2026-12-01": "2 1m30s 100 20 30 4 1.50",
		"TOTAL":      "2 1m30s 100 20 30 4 1.50",
		"team":       "3.20 - 42.50 200.00 yes",
	} {
		if got := line(res.out, first); got != want {
			t.Errorf("%s: %q, want %q:\n%s", first, got, want, res.out)
		}
	}
	for _, want := range []string{"Merged pull requests: 3", "estimate at list price", "3 of 10 requests report no price"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}

	res = run(t, envFor(srv), "", "usage", "--by", "model")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	// The control character of the label is replaced, and the two days are one row.
	for first, want := range map[string]string{
		"opus": "[2J 4 3m0s 200 40 60 8 3.00",
		"-":    "2 1m30s 100 20 30 4 1.50",
	} {
		if got := line(res.out, first); got != want {
			t.Errorf("%s: %q, want %q:\n%s", first, got, want, res.out)
		}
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
	srv := usageAPI(t, 9, `[]`)
	res := run(t, envFor(srv), "", "usage")
	if res.code != 0 || !strings.Contains(res.out, "No budgets.") || !strings.Contains(res.out, "1 of 10 requests") {
		t.Errorf("%d %s%s", res.code, res.out, res.errOut)
	}
	res = run(t, envFor(srv), "", "usage", "-o", "json")
	if !strings.Contains(res.out, `"budgets": []`) {
		t.Errorf("json: %s", res.out)
	}
}
