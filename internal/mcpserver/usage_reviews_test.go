// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestUsageReviewTools(t *testing.T) {
	t.Parallel()
	id, projectID := uuid.New(), uuid.New()
	waited := 90.0
	review := gen.UsageReview{
		Id: id, State: gen.ReviewDone, Findings: []gen.UsageReviewFinding{},
		Numbers: &gen.UsageReviewNumbers{PersonWait: &gen.UsageReviewPersonWait{Seconds: &waited, DoneTasks: 1, Tasks: []gen.UsageReviewTaskWait{}}},
	}
	var (
		mu     sync.Mutex
		bodies = map[string]string{}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		mu.Lock()
		bodies[key] = string(raw)
		mu.Unlock()
		status, body := http.StatusOK, any(nil)
		switch key {
		case "GET /v1/usage/reviews":
			body = gen.UsageReviewList{Items: []gen.UsageReview{review}}
		case "GET /v1/usage/reviews/" + id.String():
			body = review
		case "POST /v1/usage/reviews":
			status, body = http.StatusCreated, review
		case "GET /v1/projects":
			body = gen.ProjectList{Items: []gen.Project{{Id: projectID, Name: "shop", RunnerIds: []uuid.UUID{}}}}
		case "POST /v1/usage/reviews/" + id.String() + "/findings/1/task":
			status, body = http.StatusCreated, gen.Task{Number: 7, Title: "Fix the check"}
		case "GET /v1/settings":
			body = gen.Settings{UsageReview: &gen.UsageReviewSettings{}}
		case "PUT /v1/settings":
			body = gen.Settings{UsageReview: &gen.UsageReviewSettings{Weekly: true}}
		default:
			status = http.StatusNotFound
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	cs := connectTo(t, srv.URL)

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"usage_reviews_list", map[string]any{}, id.String()},
		{"usage_review_show", map[string]any{}, id.String()},
		{"usage_review_show", map[string]any{}, `"person_wait":{"done_tasks":1,"seconds":90`},
		{"usage_review_run", map[string]any{"from": from.Format(time.RFC3339), "to": from.AddDate(0, 0, 7).Format(time.RFC3339)}, id.String()},
		{"usage_review_create_task", map[string]any{"id": id.String(), "finding": 1, "project": "shop"}, "Fix the check"},
		{"usage_review_settings_set", map[string]any{"weekly": true}, `"weekly":true`},
	} {
		res := callTool(t, cs, tc.tool, tc.args)
		if res.IsError || !strings.Contains(text(res), tc.want) {
			t.Errorf("%s = %s", tc.tool, text(res))
		}
	}
	mu.Lock()
	sent := bodies["PUT /v1/settings"]
	mu.Unlock()
	if !strings.Contains(sent, `"usage_review":{"run":null,"weekly":true}`) {
		t.Errorf("the settings sent = %s", sent)
	}
	if res := callTool(t, cs, "usage_review_settings_set", map[string]any{}); !res.IsError {
		t.Error("a change of nothing succeeded")
	}
}
