// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
)

func TestGitHubWebhook(t *testing.T) {
	t.Parallel()
	const body = `{"repository":{"name":"r","owner":{"login":"o"}},"state":"never trusted"}`
	sign := func(secret, body string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	tests := []struct {
		name, event, signature, body string
		mounted                      bool
		status                       int
		woken                        string
	}{
		{name: "push", event: "push", signature: sign("s", body), body: body, mounted: true, status: http.StatusAccepted, woken: "o/r"},
		{name: "check suite", event: "check_suite", signature: sign("s", body), body: body, mounted: true, status: http.StatusAccepted, woken: "o/r"},
		{name: "another event", event: "ping", signature: sign("s", body), body: body, mounted: true, status: http.StatusAccepted},
		{name: "wrong signature", event: "push", signature: sign("x", body), body: body, mounted: true, status: http.StatusUnauthorized},
		{name: "malformed", event: "push", signature: "sha256=zz", body: body, mounted: true, status: http.StatusUnauthorized},
		{name: "altered", event: "push", signature: sign("s", body), body: body + " ", mounted: true, status: http.StatusUnauthorized},
		{name: "invalid JSON", event: "push", signature: sign("s", "{"), body: "{", mounted: true, status: http.StatusBadRequest},
		{name: "missing owner", event: "push", signature: sign("s", "{}"), body: "{}", mounted: true, status: http.StatusAccepted},
		{name: "no signature", event: "push", body: body, mounted: true, status: http.StatusUnauthorized},
		{name: "too large", event: "push", signature: "sha256=00", body: strings.Repeat("x", httpserver.MaxBodyBytes+1), mounted: true, status: http.StatusRequestEntityTooLarge},
		// Without a secret there is no route: the request is refused like any other without an Origin.
		{name: "not mounted", event: "push", signature: sign("", body), body: body, status: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			woken := ""
			opts := httpserver.Options{API: &httpserver.API{}, Sessions: refuseAll{}, Metrics: httpserver.NewMetrics(), AllowedHosts: []string{"api.example.com"}}
			if tt.mounted {
				opts.Routes = []httpserver.Route{{
					Pattern: httpserver.PatternGitHubChecksWebhook,
					Handler: httpserver.GitHubChecksWebhook([]byte("s"), "", func(o, r string) { woken = o + "/" + r }),
				}}
			}
			h, err := httpserver.New(opts)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/hooks/github-checks", strings.NewReader(tt.body))
			req.Host = "api.example.com"
			req.Header.Set("X-GitHub-Event", tt.event)
			req.Header.Set("X-Hub-Signature-256", tt.signature)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.status || woken != tt.woken {
				t.Errorf("status = %d, woken = %q: %s", rec.Code, woken, rec.Body.String())
			}
		})
	}
}

func TestHookRateLimits(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		github := incoming.NewGitHub(incoming.GitHubOptions{WebhookSecret: "issues"})
		h, _, _ := newTestHandler(t, func(opts *httpserver.Options) {
			opts.Sessions = refuseAll{}
			opts.Incoming = incoming.New(incoming.Options{Adapters: []incoming.Adapter{github}})
			opts.HookLimiter = auth.NewLimiter(1, 1500*time.Millisecond, nil)
			opts.Routes = []httpserver.Route{{
				Pattern: httpserver.PatternGitHubChecksWebhook,
				Handler: httpserver.GitHubChecksWebhook([]byte("checks"), "", func(string, string) { t.Error("unsigned request woke checks") }),
			}}
		})
		if rec := do(h, http.MethodPost, "/v1/hooks/linear", nil, nil); rec.Code != http.StatusNotFound || decodeProblem(t, rec).Code != gen.NotFound {
			t.Errorf("disabled Linear hook = %d", rec.Code)
		}
		for _, tc := range []struct {
			path  string
			limit int
			retry string
		}{
			{"/v1/hooks/github", 1, "2"}, {"/v1/hooks/github-checks", 600, "61"},
		} {
			for range tc.limit {
				rec := do(h, http.MethodPost, tc.path, nil, nil)
				if rec.Code != http.StatusUnauthorized || decodeProblem(t, rec).Code != gen.Unauthenticated {
					t.Fatalf("%s without signature = %d", tc.path, rec.Code)
				}
			}
			rec := do(h, http.MethodPost, tc.path, nil, nil)
			if rec.Code != http.StatusTooManyRequests || decodeProblem(t, rec).Code != gen.RateLimited || rec.Header().Get("Retry-After") != tc.retry {
				t.Errorf("%s = %d, retry after %q", tc.path, rec.Code, rec.Header().Get("Retry-After"))
			}
		}
	})
}
