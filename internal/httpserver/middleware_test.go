// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

type panicAPI struct{ httpserver.Server }

func (panicAPI) GetMe(context.Context, gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	panic("boom with a secret")
}

func TestRequestID(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, nil)

	tests := []struct {
		name   string
		header string
		want   string
	}{
		{"generated", "", "generated-id"},
		{"kept", "client-id_1.2", "client-id_1.2"},
		{"replaced when it has odd characters", "bad id\"{}", "generated-id"},
		{"replaced when too long", strings.Repeat("a", 65), "generated-id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := map[string]string{}
			if tt.header != "" {
				header["X-Request-ID"] = tt.header
			}
			rec := do(h, http.MethodGet, "/healthz", nil, header)
			if got := rec.Header().Get("X-Request-ID"); got != tt.want {
				t.Errorf("X-Request-ID = %q, want %q", got, tt.want)
			}
		})
	}

	for _, line := range logs.lines(t) {
		if line["request_id"] == nil || line["request_id"] == "" {
			t.Errorf("log line without request_id: %v", line)
		}
	}
}

func TestRequestLog(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, nil)

	do(h, http.MethodGet, "/api/v1/projects?cursor=secret-cursor", nil, nil)

	lines := logs.lines(t)
	if len(lines) != 1 {
		t.Fatalf("got %d log lines, want 1: %v", len(lines), lines)
	}
	l := lines[0]
	if l["msg"] != "request" || l["method"] != "GET" || l["path"] != "/api/v1/projects" ||
		l["route"] != "GET /api/v1/projects" || l["status"] != float64(501) {
		t.Errorf("unexpected log line: %v", l)
	}
	if strings.Contains(logs.String(), "secret-cursor") {
		t.Error("the query string is in the log")
	}
}

func TestHostCheck(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.AllowedHosts = []string{"api.example.com", "localhost", "127.0.0.1:8080", "[::1]"}
	})

	tests := []struct {
		host string
		want int
	}{
		{"api.example.com", http.StatusNotImplemented},
		{"API.example.com", http.StatusNotImplemented},
		{"api.example.com:8443", http.StatusNotImplemented},
		{"localhost:3000", http.StatusNotImplemented},
		{"127.0.0.1:8080", http.StatusNotImplemented},
		{"127.0.0.1:9999", http.StatusBadRequest},
		{"[::1]:8080", http.StatusNotImplemented},
		{"evil.example.com", http.StatusBadRequest},
		{"api.example.com.evil.com", http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			rec := do(h, http.MethodGet, "/api/v1/projects", nil, map[string]string{"Host": tt.host})
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if tt.want == http.StatusBadRequest {
				if p := decodeProblem(t, rec); p.Code != gen.ValidationFailed {
					t.Errorf("code = %s", p.Code)
				}
			}
		})
	}
}

func TestHostCheckSparesProbes(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	for _, path := range []string{"/healthz", "/readyz"} {
		if rec := do(h, http.MethodGet, path, nil, map[string]string{"Host": "10.0.0.7:8080"}); rec.Code != http.StatusOK {
			t.Errorf("%s with a foreign host = %d, want 200", path, rec.Code)
		}
	}
}

func TestOriginCheck(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	tests := []struct {
		name   string
		method string
		origin string
		want   int
	}{
		{"write with allowed origin", http.MethodPost, testOrigin, http.StatusNotImplemented},
		{"write with foreign origin", http.MethodPost, "https://evil.example.com", http.StatusForbidden},
		{"write without origin", http.MethodPost, "", http.StatusForbidden},
		{"write with null origin", http.MethodDelete, "null", http.StatusForbidden},
		{"put with foreign origin", http.MethodPut, "https://evil.example.com", http.StatusForbidden},
		{"patch without origin", http.MethodPatch, "", http.StatusForbidden},
		{"read without origin", http.MethodGet, "", http.StatusNotImplemented},
		{"read with foreign origin", http.MethodGet, "https://evil.example.com", http.StatusNotImplemented},
	}
	paths := map[string]string{
		http.MethodPost:   "/api/v1/auth/logout",
		http.MethodDelete: "/api/v1/push/subscriptions/0190a000-0000-7000-8000-000000000000",
		http.MethodPut:    "/api/v1/runners/0190a000-0000-7000-8000-000000000000",
		http.MethodPatch:  "/api/v1/projects/0190a000-0000-7000-8000-000000000000",
		http.MethodGet:    "/api/v1/projects",
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := map[string]string{"Content-Type": "application/json"}
			if tt.origin != "" {
				header["Origin"] = tt.origin
			}
			rec := do(h, tt.method, paths[tt.method], strings.NewReader("{}"), header)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if tt.want == http.StatusForbidden {
				if p := decodeProblem(t, rec); p.Code != gen.OriginNotAllowed {
					t.Errorf("code = %s, want origin_not_allowed", p.Code)
				}
			}
		})
	}
}

func TestCORS(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	t.Run("allowed origin gets credentials and the exposed header", func(t *testing.T) {
		rec := do(h, http.MethodGet, "/api/v1/projects", nil, map[string]string{"Origin": testOrigin})
		hd := rec.Header()
		if hd.Get("Access-Control-Allow-Origin") != testOrigin || hd.Get("Access-Control-Allow-Credentials") != "true" ||
			hd.Get("Access-Control-Expose-Headers") != "X-Recording-Size" {
			t.Errorf("headers = %v", hd)
		}
		if !strings.Contains(hd.Get("Vary"), "Origin") {
			t.Errorf("Vary = %q", hd.Get("Vary"))
		}
	})
	t.Run("foreign origin gets nothing", func(t *testing.T) {
		rec := do(h, http.MethodGet, "/api/v1/projects", nil, map[string]string{"Origin": "https://evil.example.com"})
		for name := range rec.Header() {
			if strings.HasPrefix(name, "Access-Control-") {
				t.Errorf("unexpected header %s", name)
			}
		}
	})
	t.Run("no wildcard with credentials", func(t *testing.T) {
		rec := do(h, http.MethodGet, "/api/v1/projects", nil, map[string]string{"Origin": testOrigin})
		if rec.Header().Get("Access-Control-Allow-Origin") == "*" {
			t.Error("wildcard origin")
		}
	})
	t.Run("preflight of an allowed origin", func(t *testing.T) {
		rec := do(h, http.MethodOptions, "/api/v1/tasks", nil, map[string]string{
			"Origin": testOrigin, "Access-Control-Request-Method": "POST",
		})
		if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Methods") == "" ||
			rec.Header().Get("Access-Control-Allow-Origin") != testOrigin {
			t.Errorf("preflight = %d %v", rec.Code, rec.Header())
		}
	})
	t.Run("preflight of a foreign origin", func(t *testing.T) {
		rec := do(h, http.MethodOptions, "/api/v1/tasks", nil, map[string]string{
			"Origin": "https://evil.example.com", "Access-Control-Request-Method": "POST",
		})
		if rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Access-Control-Allow-Methods") != "" {
			t.Errorf("preflight headers = %v", rec.Header())
		}
	})
}

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	// An error answer carries them too.
	for _, path := range []string{"/api/v1/projects", "/healthz", "/nowhere"} {
		hd := do(h, http.MethodGet, path, nil, nil).Header()
		csp := hd.Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe-") {
			t.Errorf("%s: CSP = %q", path, csp)
		}
		if hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Referrer-Policy") != "same-origin" ||
			!strings.Contains(hd.Get("Strict-Transport-Security"), "max-age=") {
			t.Errorf("%s: headers = %v", path, hd)
		}
	}
}

func TestBodyLimit(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)
	header := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}

	t.Run("declared length too large", func(t *testing.T) {
		body := strings.NewReader(`{"name":"` + strings.Repeat("a", httpserver.MaxBodyBytes) + `"}`)
		rec := do(h, http.MethodPost, "/api/v1/projects", body, header)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d", rec.Code)
		}
		if p := decodeProblem(t, rec); p.Code != gen.PayloadTooLarge {
			t.Errorf("code = %s", p.Code)
		}
	})
	t.Run("unknown length too large", func(t *testing.T) {
		body := io.NopCloser(io.MultiReader(
			strings.NewReader(`{"name":"`),
			strings.NewReader(strings.Repeat("a", 2*httpserver.MaxBodyBytes)),
			strings.NewReader(`"}`),
		))
		rec := do(h, http.MethodPost, "/api/v1/projects", body, header)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
		if p := decodeProblem(t, rec); p.Code != gen.PayloadTooLarge {
			t.Errorf("code = %s", p.Code)
		}
	})
	t.Run("small body passes", func(t *testing.T) {
		rec := do(h, http.MethodPost, "/api/v1/projects", strings.NewReader(`{"name":"x"}`), header)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("status = %d, want 501", rec.Code)
		}
	})
}

func TestRecovery(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, func(o *httpserver.Options) { o.API = panicAPI{} })

	rec := do(h, http.MethodGet, "/api/v1/me", nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if p := decodeProblem(t, rec); p.Code != gen.Internal {
		t.Errorf("code = %s", p.Code)
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Error("the panic value is in the answer")
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("no request ID on the answer")
	}

	var logged bool
	for _, l := range logs.lines(t) {
		if l["msg"] == "panic in handler" && l["level"] == "ERROR" && l["stack"] != nil && l["request_id"] != nil {
			logged = true
		}
	}
	if !logged {
		t.Errorf("panic not logged with stack and request ID:\n%s", logs.String())
	}

	// The server keeps serving after a panic.
	if rec := do(h, http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("healthz after panic = %d", rec.Code)
	}
}

func TestUnknownPathIsProblem(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	rec := do(h, http.MethodGet, "/nowhere", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if p := decodeProblem(t, rec); p.Code != gen.NotFound {
		t.Errorf("code = %s", p.Code)
	}
}

func TestBadParameterIsValidationFailed(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	rec := do(h, http.MethodGet, "/api/v1/projects/not-a-uuid", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if p := decodeProblem(t, rec); p.Code != gen.ValidationFailed {
		t.Errorf("code = %s", p.Code)
	}
}
