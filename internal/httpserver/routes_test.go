// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// handByHand are the operations the server mounts by hand later.
var handByHand = []string{"watchRunTerminal", "connectRunner", "watchEvents"}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// TestEveryGeneratedRouteAnswers501 walks every operation of the contract and
// proves it answers 501 as problem+json until a step implements it. Replace
// the case of an operation here when its handler lands.
func TestEveryGeneratedRouteAnswers501(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("load the embedded spec: %v", err)
	}

	var tested int
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if slices.Contains(handByHand, op.OperationID) {
				continue
			}
			t.Run(op.OperationID, func(t *testing.T) {
				url := "/api/v1" + pathParam.ReplaceAllString(path, "0190a000-0000-7000-8000-000000000000")
				header := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}
				var body io.Reader
				if op.RequestBody != nil {
					body = strings.NewReader("{}")
				}
				rec := do(h, method, url, body, header)

				if rec.Code != http.StatusNotImplemented {
					t.Fatalf("%s %s = %d, want 501: %s", method, url, rec.Code, rec.Body.String())
				}
				if p := decodeProblem(t, rec); p.Code != gen.Internal {
					t.Errorf("code = %s, want internal", p.Code)
				}
			})
			tested++
		}
	}
	if tested < 40 {
		t.Errorf("walked only %d operations, the contract has more", tested)
	}
}

func TestHandByHandRoutesAreNotMounted(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	for _, path := range []string{"/api/v1/events", "/api/v1/runner/connect", "/api/v1/runs/0190a000-0000-7000-8000-000000000000/terminal"} {
		if rec := do(h, http.MethodGet, path, nil, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 until it is mounted by hand", path, rec.Code)
		}
	}
}

func TestMetricsUseRouteTemplates(t *testing.T) {
	t.Parallel()
	h, _, metrics := newTestHandler(t, nil)

	do(h, http.MethodGet, "/api/v1/projects/0190a000-0000-7000-8000-000000000000", nil, nil)
	do(h, http.MethodGet, "/random/0190a000", nil, nil)

	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	out := rec.Body.String()

	for _, want := range []string{
		`windkraft_http_requests_total{method="GET",route="GET /api/v1/projects/{project_id}",status="501"} 1`,
		`windkraft_http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`windkraft_http_request_duration_seconds_bucket{method="GET",route="GET /api/v1/projects/{project_id}"`,
		"go_goroutines",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	if strings.Contains(out, "0190a000") {
		t.Error("an ID reached a metric label")
	}
}
