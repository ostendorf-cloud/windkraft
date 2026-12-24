// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTasksHoldAndEndHold(t *testing.T) {
	t.Parallel()
	f, _, orchestrator, personal, header := newLogReasonFake(t)

	r := run(t, orchestrator, "", "tasks", "hold", "42", "--reason", "Waits for\nthe release.", "--until", "42")
	if r.code != 0 || !strings.Contains(r.out, "Held task #42") {
		t.Fatalf("hold: %d %q %q", r.code, r.out, r.errOut)
	}
	if method, path := lastRequestOf(t, f); method != http.MethodPost || path != "/v1/tasks/"+task42.String()+"/hold" {
		t.Errorf("hold request = %s %s", method, path)
	}
	// The reason of the hold is its log reason as well, on one line.
	body := f.lastBody()
	if *header != "Waits for the release." || !strings.Contains(body, `"until_task_id":"`+task42.String()+`"`) ||
		!strings.Contains(body, `"reason":"Waits for\nthe release."`) {
		t.Errorf("header %q, body %q", *header, body)
	}
	if r := run(t, personal, "", "tasks", "hold", "42"); r.code != exitUsage {
		t.Errorf("without a reason: %d %q", r.code, r.errOut)
	}

	r = run(t, personal, "", "tasks", "end-hold", "42")
	if r.code != 0 || !strings.Contains(r.out, "Hold ended of task #42") {
		t.Fatalf("end-hold: %d %q %q", r.code, r.out, r.errOut)
	}
	if method, path := lastRequestOf(t, f); method != http.MethodDelete || path != "/v1/tasks/"+task42.String()+"/hold" {
		t.Errorf("end-hold request = %s %s", method, path)
	}
}

// The status, the list of what waits and the orchestrator say what holds an
// item and that the orchestrator does not react.
func TestTheOutputOfAHoldAndASilentOrchestrator(t *testing.T) {
	t.Parallel()
	const item = `{"id":"0192f0a0-0000-7000-8000-000000000042","kind":"task","reason":"human_step","audience":"person",` +
		`"waiting_since":"2026-12-23T14:00:00Z","open_proposals":0,"project_name":"shop",` +
		`"task":{"number":42,"title":"Plan","priority":"normal","person_reason":"no_reaction","no_reaction_since":"2026-12-23T14:05:00Z",` +
		`"hold":{"reason":"Waits for the release.","until_task":{"number":41},"held_by":{"by_orchestrator":true},"created_at":"2026-12-23T14:00:00Z"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/inbox":
			_, _ = io.WriteString(w, `{"total":1,"items":[`+item+`]}`)
		case "/v1/orchestrator":
			_, _ = io.WriteString(w, `{"mode":"external","authority":[],"open_proposals":0,"no_reaction_minutes":45,`+
				`"not_reacting":{"cause":"no_call","since":"2026-12-23T14:30:00Z"}}`)
		default:
			_, _ = io.WriteString(w, `{"items":[]}`)
		}
	}))
	t.Cleanup(srv.Close)

	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"status"}, []string{
			"The orchestrator does not react (no_call) since 2026-12-23T14:30:00Z",
			"(no_reaction) since 2026-12-23T14:05:00Z", "[held: Waits for the release. (until #41)]",
		}},
		{[]string{"tasks", "list", "--attention", "person"}, []string{"Plan [held: Waits for the release. (until #41)]"}},
		{[]string{"orchestrator", "show"}, []string{
			"state: does not react (no_call) since 2026-12-23T14:30:00Z", "after: 45 minutes",
		}},
	} {
		r := run(t, envFor(srv), "", c.args...)
		for _, want := range c.want {
			if r.code != 0 || !strings.Contains(r.out, want) {
				t.Errorf("%v: %d, no %q in %q %q", c.args, r.code, want, r.out, r.errOut)
			}
		}
	}
}
