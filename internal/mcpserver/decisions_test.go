// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestDecisionToolsCallTheirPaths(t *testing.T) {
	t.Parallel()
	id, project := uuid.NewString(), uuid.NewString()
	var called []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = append(called, r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/decisions":
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		case "/v1/decisions/" + id:
			_, _ = w.Write([]byte(`{"id":"` + id + `","body":"Because of the phones."}`))
		case "/v1/projects/" + project:
			_, _ = w.Write([]byte(`{"id":"` + project + `","name":"shop"}`))
		default:
			_, _ = w.Write([]byte(`{"concept":"A shop.","commit":null,"indexed_at":null,"skipped":null}`))
		}
	}))
	t.Cleanup(api.Close)
	cs := connectTo(t, api.URL)

	res := callTool(t, cs, "decisions_list", map[string]any{"query": "phone width", "scope": "global", "status": []string{"accepted"}})
	if res.IsError {
		t.Fatalf("decisions_list: %s", text(res))
	}
	for _, want := range []string{"/v1/decisions?", "q=phone+width", "scope=global", "status=accepted", "limit=50"} {
		if !strings.Contains(called[0], want) {
			t.Errorf("%q lacks %q", called[0], want)
		}
	}
	if res := callTool(t, cs, "decision_show", map[string]any{"id": id}); res.IsError || !strings.Contains(text(res), "Because of the phones.") {
		t.Errorf("decision_show: %s", text(res))
	}
	if res := callTool(t, cs, "project_concept", map[string]any{"project": project}); res.IsError || !strings.Contains(text(res), "A shop.") {
		t.Errorf("project_concept: %s", text(res))
	}
	if last := called[len(called)-1]; last != "/v1/projects/"+project+"/concept?" {
		t.Errorf("concept path = %q", last)
	}
}
