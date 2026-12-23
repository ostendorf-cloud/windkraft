// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func activityAPI(t *testing.T) map[string]string {
	t.Helper()
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	number := func(v float64) *float64 { return &v }
	slots, left := 2, 30
	account := "claude-a"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var answer any
		switch req.URL.Path {
		case "/v1/activity/today":
			answer = gen.ActivityToday{Date: openapi_types.Date{Time: at}, TimeZone: req.URL.Query().Get("time_zone"), Open: 5, Running: 2, Waiting: gen.ActivityWaitingCounts{Total: 3, Person: 3}}
		case "/v1/activity/tasks":
			answer = gen.TaskActivity{
				RecordedFrom: &at, TimeZone: "UTC",
				Points: []gen.TaskActivityPoint{{Start: at, Kind: gen.TaskActivityKindRunner, Reason: "no_slot", Average: 1.25}},
				Days:   []gen.ActivityDay{{Date: openapi_types.Date{Time: at}, Opened: 4}},
			}
		case "/v1/activity/resources":
			answer = gen.ResourceActivity{
				Runners:  []gen.RunnerLoad{{Name: "work\x1b[31mstation", Points: []gen.RunnerLoadPoint{{Start: at, CpuPercent: number(12), Slots: &slots}}}},
				Accounts: []gen.AccountQuota{{Account: account, Points: []gen.AccountQuotaPoint{{Start: at, LeftPercent: left, Window: "week"}}}},
			}
		case "/v1/activity/limits":
			if req.URL.Query().Has("bucket") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reset := at.Add(48 * time.Hour)
			answer = gen.LimitActivity{Accounts: []gen.AccountLimits{{Account: account, Windows: []gen.LimitWindow{{Window: req.URL.Query().Get("window"), Spans: []gen.LimitSpan{
				{From: at, To: at.Add(time.Hour), LeftPercent: left, ResetsAt: &reset},
				{From: at.Add(time.Hour), To: at.Add(2 * time.Hour), LeftPercent: 29},
			}}}}}}
		case "/v1/activity/reading":
			answer = gen.ActivityReading{Findings: []gen.ActivityFinding{
				{Key: gen.ActivityFindingKeyLimit, HeldSeconds: number(7200), Share: number(0.5), Account: &account, LeftPercent: &left},
				{Key: "from_a_newer_server"},
			}}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(s.Close)
	return map[string]string{"WINDKRAFT_SERVER": s.URL, "WINDKRAFT_TOKEN": "wk_test"}
}

func TestActivityCommands(t *testing.T) {
	env := activityAPI(t)
	for args, want := range map[string][]string{
		"activity today --time-zone Europe/Berlin": {"2026-12-21 (Europe/Berlin)", "Open", "for a person", "Canceled today"},
		"activity tasks --range 7d":                {"Recorded since 2026-12-21 10:00", "RUNNER", "1.25", "Start to done", "OPENED", "not known"},
		"activity resources":                       {"station", "12%", "-", "claude-a", "30%", "week"},
		"activity limits --window week":            {"RESETS", "claude-a", "week", "2026-12-21 10:00", "2026-12-21 11:00", "30%", "2026-12-23 10:00", "29%", "-"},
		"activity limits --window week -o json":    {`"left_percent": 30`, `"window": "week"`},
		"activity reading":                         {"- Tasks waited 2 h at a limit (50% of the held time). The lowest quota was 30% left on the account claude-a."},
		"activity reading -o json":                 {`"key": "limit"`},
		"activity today -o json":                   {`"open": 5`},
	} {
		res := run(t, env, "", strings.Fields(args)...)
		if res.code != 0 {
			t.Fatalf("%s: %s", args, res.errOut)
		}
		for _, w := range want {
			if !strings.Contains(res.out, w) {
				t.Errorf("%s: output lacks %q:\n%s", args, w, res.out)
			}
		}
		if strings.Contains(res.out, "\x1b") {
			t.Errorf("%s: a control character reached the terminal", args)
		}
	}
	for _, args := range []string{"activity tasks --range 1y", "activity resources --project x", "activity reading --range 2h", "activity today --range 24h", "activity limits --range 1y"} {
		if res := run(t, env, "", strings.Fields(args)...); res.code == 0 {
			t.Errorf("%s: no error", args)
		}
	}
}
