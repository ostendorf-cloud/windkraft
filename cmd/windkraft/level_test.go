// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestTasksLevel(t *testing.T) {
	t.Parallel()
	f, _, orchestrator, _, _ := newLogReasonFake(t)
	var method, path, reason, body, refusal string
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/level") && !strings.HasSuffix(r.URL.Path, "/pass-on") {
			return prev != nil && prev(w, r)
		}
		method, path, reason, body = r.Method, r.URL.Path, r.Header.Get("Windkraft-Log-Reason"), strings.TrimSpace(f.bodies[len(f.bodies)-1])
		w.Header().Set("Content-Type", "application/json")
		if refusal != "" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: refusal, Status: 409, Code: gen.InvalidState})
			return true
		}
		level := gen.NotificationLevelImportant
		_ = json.NewEncoder(w).Encode(gen.Task{Id: task42, Number: 42, Title: "Task", AttentionLevel: &level, Actions: []gen.TaskAction{}})
		return true
	}

	r := run(t, orchestrator, "", "tasks", "level", "42", "important", "--log-reason", "Three tasks wait.")
	if r.code != 0 || method != http.MethodPut || !strings.HasSuffix(path, "/tasks/"+task42.String()+"/level") ||
		reason != "Three tasks wait." || body != `{"level":"important"}` {
		t.Fatalf("exit %d %q: %s %s, reason %q, body %q", r.code, r.errOut, method, path, reason, body)
	}

	r = run(t, orchestrator, "", "tasks", "pass-on", "42", "--reason", "Decide.", "--level", "urgent")
	if r.code != 0 || body != `{"level":"urgent","reason":"Decide."}` {
		t.Fatalf("exit %d %q: body %q", r.code, r.errOut, body)
	}

	for _, args := range [][]string{
		{"tasks", "level", "42", "loud", "--log-reason", "x"},
		{"tasks", "pass-on", "42", "--reason", "x", "--level", ""},
	} {
		if r := run(t, orchestrator, "", args...); r.code != exitUsage {
			t.Errorf("%v: exit %d %q", args, r.code, r.errOut)
		}
	}
	method = ""
	if r := run(t, orchestrator, "", "tasks", "level", "42", "normal"); r.code != exitUsage || !strings.Contains(r.errOut, "--log-reason") || method != "" {
		t.Errorf("without a log reason: exit %d %q, method %q", r.code, r.errOut, method)
	}

	refusal = "urgent is not allowed now: 3 urgent notifications went out"
	if r := run(t, orchestrator, "", "tasks", "level", "42", "urgent", "--log-reason", "x"); r.code == 0 || !strings.Contains(r.errOut, refusal) {
		t.Errorf("refusal: exit %d %q", r.code, r.errOut)
	}
}
