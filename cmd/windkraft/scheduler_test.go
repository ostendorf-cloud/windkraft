// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func schedulerAPI(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestScheduler(t *testing.T) {
	srv := schedulerAPI(t, `{"paused":true,"running_tasks":24,"waiting":3,
		"agent_types":[{"agent_type":"claude","running":2,"slots":4}],
		"limit_pauses":[{"account":"personal\u001b","agent_type":"claude","paused_until":"2026-12-24T23:00:00+01:00"}],
		"budget_stops":[{"account":"team","period":"daily","spent_usd":21,"budget_usd":20,"until":"2026-12-25T00:00:00Z"}]}`)
	res := run(t, envFor(srv), "", "scheduler")
	if res.code != 0 {
		t.Fatal(res.errOut)
	}
	out := strings.Join(strings.Fields(res.out), " ")
	for _, want := range []string{
		"Paused: yes", "Running: 24 (3 waiting for a slot)", "AGENT RUNNING SLOTS claude 2 4",
		"Limit pauses ACCOUNT AGENT PAUSED UNTIL personal claude 2026-12-24 22:00",
		"Budget stops ACCOUNT PERIOD SPENT USD BUDGET USD UNTIL team daily 21.00 20.00 2026-12-25 00:00",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if strings.ContainsRune(res.out, 0x1b) {
		t.Errorf("a control character reaches the terminal: %q", res.out)
	}
	res = run(t, envFor(srv), "", "scheduler", "-o", "json")
	if res.code != 0 || !strings.Contains(res.out, `"budget_stops"`) || !strings.Contains(res.out, `"paused": true`) {
		t.Errorf("json: %d %s%s", res.code, res.out, res.errOut)
	}

	srv = schedulerAPI(t, `{"paused":false,"running_tasks":0,"waiting":0,"agent_types":[],"limit_pauses":[],"budget_stops":[]}`)
	res = run(t, envFor(srv), "", "scheduler")
	if res.code != 0 || !strings.Contains(res.out, "Paused: no\nRunning: 0\n") || strings.Contains(res.out, "Limit pauses") || strings.Contains(res.out, "Budget stops") {
		t.Errorf("empty: %d %s%s", res.code, res.out, res.errOut)
	}
}
