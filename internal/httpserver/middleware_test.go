// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

const validProject = `{"name":"x","repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000"}`

type panicAPI struct{ *httpserver.API }

func (panicAPI) GetMe(context.Context, gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	panic("boom with a secret")
}

// halfWrittenAPI writes the start of an answer and then panics.
type halfWrittenAPI struct{ *httpserver.API }

func (halfWrittenAPI) GetMe(context.Context, gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	return halfWritten{}, nil
}

type halfWritten struct{}

func (halfWritten) VisitGetMeResponse(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{"))
	panic("after the header")
}

// failingAPI returns an error with a cause.
type failingAPI struct{ *httpserver.API }

func (failingAPI) GetMe(context.Context, gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	return nil, errors.New("pq: connection to 10.0.0.5 refused")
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

	checkResponse(t, do(h, http.MethodGet, "/v1/projects?cursor=secret-cursor", nil, nil), http.StatusOK, `"name":"sample"`)

	lines := logs.lines(t)
	if len(lines) != 1 {
		t.Fatalf("got %d log lines, want 1: %v", len(lines), lines)
	}
	l := lines[0]
	if l["msg"] != "request" || l["method"] != "GET" || l["path"] != "/v1/projects" ||
		l["route"] != "GET /v1/projects" || l["status"] != float64(http.StatusOK) {
		t.Errorf("unexpected log line: %v", l)
	}
	if strings.Contains(logs.String(), "secret-cursor") {
		t.Error("the query string is in the log")
	}
}

func TestServerErrorIsLoggedOnceWithItsCause(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, func(o *httpserver.Options) { o.API = failingAPI{} })

	rec := do(h, http.MethodGet, "/v1/me", nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Error("the cause is in the answer")
	}
	lines := logs.lines(t)
	if len(lines) != 1 {
		t.Fatalf("got %d log lines, want 1: %v", len(lines), lines)
	}
	if lines[0]["level"] != "ERROR" || !strings.Contains(lines[0]["error"].(string), "10.0.0.5") {
		t.Errorf("log line = %v", lines[0])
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
		{"api.example.com", http.StatusOK},
		{"API.example.com", http.StatusOK},
		{"api.example.com:8443", http.StatusOK},
		{"localhost:3000", http.StatusOK},
		{"127.0.0.1:8080", http.StatusOK},
		{"127.0.0.1:9999", http.StatusMisdirectedRequest},
		{"[::1]:8080", http.StatusOK},
		{"evil.example.com", http.StatusMisdirectedRequest},
		{"api.example.com.evil.com", http.StatusMisdirectedRequest},
		{"api.example.com.", http.StatusMisdirectedRequest},
		{"api.example.com.:8443", http.StatusMisdirectedRequest},
		{"", http.StatusMisdirectedRequest},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			rec := do(h, http.MethodGet, "/v1/projects", nil, map[string]string{"Host": tt.host})
			if tt.want == http.StatusOK {
				checkResponse(t, rec, tt.want, `"name":"sample"`)
				return
			}
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if tt.want == http.StatusMisdirectedRequest {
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

func TestOriginCheckOnWrites(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)
	const id = "0190a000-0000-7000-8000-000000000000"

	tests := []struct {
		name   string
		method string
		path   string
		origin string
		want   int
	}{
		{"write with allowed origin", http.MethodPost, "/v1/auth/logout", testOrigin, http.StatusNoContent},
		{"delete with allowed origin", http.MethodDelete, "/v1/push/subscriptions/" + id, testOrigin, http.StatusNoContent},
		{"write with foreign origin", http.MethodPost, "/v1/auth/logout", "https://evil.example.com", http.StatusForbidden},
		{"write without origin", http.MethodPost, "/v1/auth/logout", "", http.StatusForbidden},
		{"delete with null origin", http.MethodDelete, "/v1/push/subscriptions/" + id, "null", http.StatusForbidden},
		{"put with foreign origin", http.MethodPut, "/v1/runners/" + id, "https://evil.example.com", http.StatusForbidden},
		{"patch without origin", http.MethodPatch, "/v1/projects/" + id, "", http.StatusForbidden},
		{"read without origin", http.MethodGet, "/v1/projects", "", http.StatusOK},
		{"read with foreign origin", http.MethodGet, "/v1/projects", "https://evil.example.com", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := map[string]string{"Content-Type": "application/json"}
			if tt.origin != "" {
				header["Origin"] = tt.origin
			}
			rec := do(h, tt.method, tt.path, strings.NewReader("{}"), header)
			if tt.want == http.StatusOK {
				checkResponse(t, rec, tt.want, `"name":"sample"`)
				return
			}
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

func TestOriginCheckOnWebsocketUpgrades(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)
	upgrade := func(origin string) map[string]string {
		header := map[string]string{"Connection": "keep-alive, Upgrade", "Upgrade": "WebSocket"}
		if origin != "" {
			header["Origin"] = origin
		}
		return header
	}

	tests := []struct {
		name   string
		path   string
		header map[string]string
		want   int
	}{
		{"foreign origin", "/v1/runs/0190a000-0000-7000-8000-000000000000/terminal", upgrade("https://evil.example.com"), http.StatusForbidden},
		{"missing origin", "/v1/runs/0190a000-0000-7000-8000-000000000000/terminal", upgrade(""), http.StatusForbidden},
		{"foreign origin on the event stream", "/v1/events", upgrade("https://evil.example.com"), http.StatusForbidden},
		{"allowed origin", "/v1/runs/0190a000-0000-7000-8000-000000000000/terminal", upgrade(testOrigin), http.StatusNotFound},
		{"runner connection needs no origin", "/v1/runner/connect", upgrade(""), http.StatusNotFound},
		{"runner path prefix is not exempt", "/v1/runner/connect/x", upgrade(""), http.StatusForbidden},
		{"plain read of the same path", "/v1/events", map[string]string{}, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(h, http.MethodGet, tt.path, nil, tt.header)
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

	t.Run("allowed origin gets credentials and the exposed headers", func(t *testing.T) {
		rec := do(h, http.MethodGet, "/v1/projects", nil, map[string]string{"Origin": testOrigin})
		hd := rec.Header()
		if hd.Get("Access-Control-Allow-Origin") != testOrigin || hd.Get("Access-Control-Allow-Credentials") != "true" ||
			hd.Get("Access-Control-Expose-Headers") != "X-Recording-Size, X-Request-ID" {
			t.Errorf("headers = %v", hd)
		}
	})
	t.Run("foreign origin gets nothing but Vary", func(t *testing.T) {
		rec := do(h, http.MethodGet, "/v1/projects", nil, map[string]string{"Origin": "https://evil.example.com"})
		for name := range rec.Header() {
			if strings.HasPrefix(name, "Access-Control-") {
				t.Errorf("unexpected header %s", name)
			}
		}
	})
	t.Run("Vary Origin on every answer", func(t *testing.T) {
		for _, origin := range []string{"", testOrigin, "https://evil.example.com"} {
			header := map[string]string{}
			if origin != "" {
				header["Origin"] = origin
			}
			for _, path := range []string{"/v1/projects", "/nowhere", "/healthz"} {
				if v := do(h, http.MethodGet, path, nil, header).Header().Values("Vary"); !strings.Contains(strings.Join(v, ","), "Origin") {
					t.Errorf("%s with origin %q: Vary = %v", path, origin, v)
				}
			}
		}
	})
	t.Run("preflight of an allowed origin", func(t *testing.T) {
		rec := do(h, http.MethodOptions, "/v1/tasks", nil, map[string]string{
			"Origin": testOrigin, "Access-Control-Request-Method": "POST",
		})
		if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Methods") == "" ||
			rec.Header().Get("Access-Control-Allow-Origin") != testOrigin {
			t.Errorf("preflight = %d %v", rec.Code, rec.Header())
		}
	})
	t.Run("preflight of a foreign origin", func(t *testing.T) {
		rec := do(h, http.MethodOptions, "/v1/tasks", nil, map[string]string{
			"Origin": "https://evil.example.com", "Access-Control-Request-Method": "POST",
		})
		if rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Access-Control-Allow-Methods") != "" {
			t.Errorf("preflight headers = %v", rec.Header())
		}
	})
}

func TestSecurityHeadersOnEveryAnswer(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.API = panicAPI{} })

	tests := []struct {
		name   string
		method string
		path   string
		header map[string]string
	}{
		{"not implemented", http.MethodGet, "/v1/projects", nil},
		{"health", http.MethodGet, "/healthz", nil},
		{"not found", http.MethodGet, "/nowhere", nil},
		{"method not allowed", http.MethodPost, "/healthz", map[string]string{"Origin": testOrigin}},
		{"host rejected", http.MethodGet, "/v1/projects", map[string]string{"Host": "evil.example.com"}},
		{"empty host rejected", http.MethodGet, "/v1/projects", map[string]string{"Host": ""}},
		{"origin rejected", http.MethodPost, "/v1/auth/logout", nil},
		{"body too large", http.MethodPost, "/v1/projects", map[string]string{"Origin": testOrigin, "Content-Length": "9999999"}},
		{"validation failed", http.MethodGet, "/v1/projects?limit=0", nil},
		{"recovered panic", http.MethodGet, "/v1/me", nil},
		{"preflight", http.MethodOptions, "/v1/tasks", map[string]string{"Origin": testOrigin, "Access-Control-Request-Method": "POST"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hd := do(h, tt.method, tt.path, nil, tt.header).Header()
			csp := hd.Get("Content-Security-Policy")
			if !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe-") {
				t.Errorf("CSP = %q", csp)
			}
			if hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Referrer-Policy") != "same-origin" ||
				!strings.Contains(hd.Get("Strict-Transport-Security"), "max-age=") {
				t.Errorf("headers = %v", hd)
			}
		})
	}
}

func TestBodyLimit(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)
	header := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}

	t.Run("declared length too large", func(t *testing.T) {
		body := strings.NewReader(`{"name":"` + strings.Repeat("a", httpserver.MaxBodyBytes) + `"}`)
		rec := do(h, http.MethodPost, "/v1/projects", body, header)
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
		rec := do(h, http.MethodPost, "/v1/projects", body, header)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
		if p := decodeProblem(t, rec); p.Code != gen.PayloadTooLarge {
			t.Errorf("code = %s", p.Code)
		}
	})
	t.Run("small body passes", func(t *testing.T) {
		rec := do(h, http.MethodPost, "/v1/projects", strings.NewReader(validProject), header)
		checkResponse(t, rec, http.StatusCreated, `"name":"x"`)
	})
}

func TestBodyReadDeadline(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.BodyReadTimeout = 300 * time.Millisecond }) // 300 ms
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	// The client announces a body and sends only the start of it.
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/projects", pr)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.ContentLength = 200
	req.Host = testHost
	req.Header.Set("Origin", testOrigin)
	req.Header.Set("Content-Type", "application/json")

	type result struct {
		status int
		err    error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := srv.Client().Do(req)
		if err != nil {
			done <- result{err: err}
			return
		}
		_ = resp.Body.Close()
		done <- result{status: resp.StatusCode}
	}()
	if _, err := pw.Write([]byte(`{"name":`)); err != nil {
		t.Fatalf("write the start of the body: %v", err)
	}

	// The server gives up on the body: an error answer or a closed connection,
	// before the request reaches CreateProject.
	r := recv(t, done, "the server to give up on the slow body")
	if r.err == nil && r.status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 or a closed connection", r.status)
	}
}

func TestRecovery(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, func(o *httpserver.Options) { o.API = panicAPI{} })

	rec := do(h, http.MethodGet, "/v1/me", nil, nil)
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
		if l["msg"] == "panic in handler" && l["level"] == "ERROR" && l["stack"] != nil && l["request_id"] == rec.Header().Get("X-Request-ID") {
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

func TestPanicAfterTheHeaderAbortsTheConnection(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, func(o *httpserver.Options) { o.API = halfWrittenAPI{} })

	var got any
	func() {
		defer func() { got = recover() }()
		do(h, http.MethodGet, "/v1/me", nil, nil)
	}()
	if got != http.ErrAbortHandler { //nolint:errorlint // The sentinel is compared by value on purpose.
		t.Errorf("panic value = %v, want http.ErrAbortHandler", got)
	}
	if !strings.Contains(logs.String(), "panic in handler") || !strings.Contains(logs.String(), `"msg":"request"`) {
		t.Errorf("the panic and the request were not both logged:\n%s", logs.String())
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

func TestWrongMethodAnswers405WithAllow(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	for _, path := range []string{"/healthz", "/v1/projects"} {
		rec := do(h, http.MethodPut, path, nil, map[string]string{"Origin": testOrigin})
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("PUT %s = %d, want 405", path, rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Allow"), "GET") {
			t.Errorf("PUT %s: Allow = %q", path, rec.Header().Get("Allow"))
		}
		decodeProblem(t, rec)
	}
}

// slowAPI answers after longer than the body read deadline and reports
// whether its request context was still alive.
type slowAPI struct {
	*httpserver.API
	wait time.Duration
}

func (a slowAPI) alive(ctx context.Context) bool {
	select {
	case <-time.After(a.wait):
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (a slowAPI) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	return aliveResponse{alive: a.alive(ctx)}, nil
}

func (a slowAPI) CreateProject(ctx context.Context, _ gen.CreateProjectRequestObject) (gen.CreateProjectResponseObject, error) {
	return aliveCreate{alive: a.alive(ctx)}, nil
}

type aliveResponse struct{ alive bool }

func (r aliveResponse) VisitGetMeResponse(w http.ResponseWriter) error {
	if !r.alive {
		w.WriteHeader(http.StatusGone)
	}
	return nil
}

type aliveCreate struct{ alive bool }

func (r aliveCreate) VisitCreateProjectResponse(w http.ResponseWriter) error {
	if !r.alive {
		w.WriteHeader(http.StatusGone)
	}
	return nil
}

func TestBodyDeadlineDoesNotBoundTheHandler(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.BodyReadTimeout = 150 * time.Millisecond
		o.API = slowAPI{wait: 500 * time.Millisecond}
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	send := func(method, path, body string) int {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, reader)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		req.Host = testHost
		req.Header.Set("Origin", testOrigin)
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	if got := send(http.MethodGet, "/v1/me", ""); got != http.StatusOK {
		t.Errorf("a request without a body that outlives the deadline = %d, want 200", got)
	}
	if got := send(http.MethodPost, "/v1/projects", validProject); got != http.StatusOK {
		t.Errorf("a request with a body that outlives the deadline = %d, want 200", got)
	}
}

// A write with an Authorization header needs no Origin: no browser attaches
// the header by itself, and the CORS answer does not allow it to another origin.
func TestOriginCheckSkipsRequestsWithABearerHeader(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.Tokens = bearerOnly{} })

	tests := []struct {
		name          string
		authorization string
		origin        string
		want          int
	}{
		{"valid token without origin", "Bearer wkp_" + strings.Repeat("a", 43), "", http.StatusNoContent},
		{"valid token with foreign origin", "Bearer wkp_" + strings.Repeat("a", 43), "https://evil.example.com", http.StatusNoContent},
		{"bad token without origin", "Bearer wkp_" + strings.Repeat("b", 43), "", http.StatusUnauthorized},
		{"runner token without origin", "Bearer wkr_" + strings.Repeat("a", 43), "", http.StatusUnauthorized},
		{"no header without origin", "", "", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := map[string]string{"Content-Type": "application/json"}
			if tt.origin != "" {
				header["Origin"] = tt.origin
			}
			if tt.authorization != "" {
				header["Authorization"] = tt.authorization
			}
			rec := do(h, http.MethodPost, "/v1/auth/logout", strings.NewReader("{}"), header)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

// bearerOnly accepts one token.
type bearerOnly struct{}

func (a bearerOnly) CheckToken(ctx context.Context, value string) error {
	_, _, err := a.AuthenticateToken(ctx, value)
	return err
}

func (bearerOnly) AuthenticateToken(_ context.Context, value string) (auth.User, auth.APIToken, error) {
	if value == "wkp_"+strings.Repeat("a", 43) {
		return auth.User{Login: "tester"}, auth.APIToken{Access: "full"}, nil
	}
	return auth.User{}, auth.APIToken{}, auth.ErrUnauthenticated
}

func TestSharedRequestLogger(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	logger := httpserver.RequestLogger(slog.New(slog.NewJSONHandler(logs, nil)))
	domain := logger.With("service", "api").WithGroup("project").With("name", "example").WithGroup("update")
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.Logger = logger
		o.Routes = []httpserver.Route{{Pattern: "GET /v1/example", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			domain.DebugContext(r.Context(), "filtered")
			domain.InfoContext(r.Context(), "domain", "ok", true)
			w.WriteHeader(http.StatusNoContent)
		})}}
	})
	for _, tt := range []struct{ header, want string }{{"client-id", "client-id"}, {"", "generated-id"}, {"bad id", "generated-id"}} {
		logs.Reset()
		rec := do(h, http.MethodGet, "/v1/example", nil, map[string]string{"Cookie": "__Host-session=x", "X-Request-ID": tt.header})
		id := rec.Header().Get("X-Request-ID")
		t.Logf("response ID %q, records %s", id, logs)
		lines := logs.lines(t)
		if rec.Code != 204 || id != tt.want || len(lines) != 2 || lines[0]["msg"] != "domain" || lines[1]["msg"] != "request" {
			t.Fatalf("status %d, ID %q, logs %v", rec.Code, id, lines)
		}
		for _, line := range lines {
			if line["request_id"] != id {
				t.Errorf("want %q in %v", id, line)
			}
		}
		project, _ := lines[0]["project"].(map[string]any)
		update, _ := project["update"].(map[string]any)
		if lines[0]["service"] != "api" || project["name"] != "example" || update["ok"] != true {
			t.Errorf("lost attributes: %v", lines)
		}
	}
	logs.Reset()
	domain.InfoContext(t.Context(), "background")
	if strings.Contains(logs.String(), "request_id") {
		t.Errorf("background inherited ID: %s", logs)
	}
}
