// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestRequestValidation(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)
	json := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}

	tests := []struct {
		name   string
		method string
		target string
		body   string
		want   []gen.FieldError
	}{
		{
			name: "missing escalation reason", method: http.MethodPost, target: "/v1/tasks/0190a000-0000-7000-8000-000000000000/pass-on",
			body: `{}`, want: []gen.FieldError{{Field: "reason", Code: gen.Required}},
		},
		{
			name: "long escalation reason", method: http.MethodPost, target: "/v1/tasks/0190a000-0000-7000-8000-000000000000/pass-on",
			body: `{"reason":"` + strings.Repeat("x", 501) + `"}`, want: []gen.FieldError{{Field: "reason", Code: gen.TooLong}},
		},
		{
			name: "missing required fields", method: http.MethodPost, target: "/v1/projects", body: `{}`,
			want: []gen.FieldError{
				{Field: "name", Code: gen.Required},
				{Field: "repository_url", Code: gen.Required},
				{Field: "workflow_id", Code: gen.Required},
			},
		},
		{
			name: "too long", method: http.MethodPost, target: "/v1/projects",
			body: `{"name":"` + strings.Repeat("a", 101) + `","repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000"}`,
			want: []gen.FieldError{{Field: "name", Code: gen.TooLong}},
		},
		{
			name: "too short", method: http.MethodPost, target: "/v1/projects",
			body: `{"name":"","repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000"}`,
			want: []gen.FieldError{{Field: "name", Code: gen.TooShort}},
		},
		{
			name: "wrong type", method: http.MethodPost, target: "/v1/projects",
			body: `{"name":5,"repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000"}`,
			want: []gen.FieldError{{Field: "name", Code: gen.InvalidFormat}},
		},
		{
			name: "bad format in a nested array", method: http.MethodPost, target: "/v1/projects",
			body: `{"name":"x","repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000","runner_ids":["not-a-uuid"]}`,
			want: []gen.FieldError{{Field: "runner_ids[0]", Code: gen.InvalidFormat}},
		},
		{
			name: "query out of range", method: http.MethodGet, target: "/v1/tasks?limit=0",
			want: []gen.FieldError{{Field: "limit", Code: gen.OutOfRange}},
		},
		{
			name: "query not a number", method: http.MethodGet, target: "/v1/tasks?limit=abc",
			want: []gen.FieldError{{Field: "limit", Code: gen.InvalidFormat}},
		},
		{
			name: "path not a uuid", method: http.MethodGet, target: "/v1/projects/nope",
			want: []gen.FieldError{{Field: "project_id", Code: gen.InvalidFormat}},
		},
		{
			name: "missing body", method: http.MethodPost, target: "/v1/projects",
			want: []gen.FieldError{{Field: "body", Code: gen.Required}},
		},
		{
			name: "typo behind an allOf", method: http.MethodPatch, target: "/v1/tasks/0190a000-0000-7000-8000-000000000000",
			body: `{"limits":{"cost_usd":1,"runs":1,"run_seconds":60,"cots":1}}`,
			want: []gen.FieldError{{Field: "limits.cots", Code: gen.InvalidFormat}},
		},
		{
			name: "typo two levels down", method: http.MethodPost, target: "/v1/hosts/0190a000-0000-7000-8000-000000000000/operations",
			body: `{"kind":"setup","setup":{"agents":{"codx":true}}}`,
			want: []gen.FieldError{{Field: "setup.agents.codx", Code: gen.InvalidFormat}},
		},
		{
			name: "wrong value behind an allOf", method: http.MethodPost, target: "/v1/hosts/0190a000-0000-7000-8000-000000000000/operations",
			body: `{"kind":"setup","setup":{"agents":{},"codex_slots":0}}`,
			want: []gen.FieldError{{Field: "setup.codex_slots", Code: gen.OutOfRange}},
		},
		{
			name: "NUL in a body", method: http.MethodPost, target: "/v1/projects",
			body: `{"name":"a\u0000b","repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000"}`,
			want: []gen.FieldError{{Field: "name", Code: gen.InvalidFormat}},
		},
		{
			name: "NUL in a nested list", method: http.MethodPost, target: "/v1/workflows",
			body: `{"name":"x","steps":[{"key":"a","name":"a\u0000","type":"queue","outcomes":[{"key":"ok","to":"next"}]}]}`,
			want: []gen.FieldError{{Field: "steps[0].name", Code: gen.InvalidFormat}},
		},
		{
			name: "NUL in the query", method: http.MethodGet, target: "/v1/tasks?q=a%00b",
			want: []gen.FieldError{{Field: "q", Code: gen.InvalidFormat}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body io.Reader
			if tt.body != "" {
				body = strings.NewReader(tt.body)
			}
			resp := do(h, tt.method, tt.target, body, json)
			if resp.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", resp.Code, resp.Body.String())
			}
			p := decodeProblem(t, resp)
			if p.Code != gen.ValidationFailed {
				t.Errorf("code = %s", p.Code)
			}
			var got []gen.FieldError
			if p.Errors != nil {
				got = *p.Errors
			}
			if diff := cmp.Diff(tt.want, got, cmpopts.SortSlices(func(a, b gen.FieldError) bool { return a.Field < b.Field })); diff != "" {
				t.Errorf("errors mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidationAnswerHasNoLibraryText(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, nil)
	header := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}

	for _, body := range []string{`{"name":`, `not json`, `[1,2]`, `{"name":"x","extra":{"a":[}`} {
		resp := do(h, http.MethodPost, "/v1/projects", strings.NewReader(body), header)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("body %q: status = %d", body, resp.Code)
		}
		out := resp.Body.String()
		for _, leak := range []string{"json:", "unexpected", "cannot unmarshal", "kin-openapi", "schema", "gen.", "invalid character", "EOF", "Request body"} {
			if strings.Contains(out, leak) {
				t.Errorf("body %q: the answer contains %q: %s", body, leak, out)
			}
		}
		decodeProblem(t, resp)
	}
	if !strings.Contains(logs.String(), `"error"`) {
		t.Error("the cause is not in the log")
	}
}

func TestValidRequestPasses(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)

	resp := do(h, http.MethodPost, "/v1/projects", strings.NewReader(validProject),
		map[string]string{"Origin": testOrigin, "Content-Type": "application/json"})
	checkResponse(t, resp, http.StatusCreated, `"name":"x"`)
}

func TestValidationAppliesToEveryServedRequest(t *testing.T) {
	t.Parallel()
	h, logs, _ := newTestHandler(t, nil)

	tests := []struct {
		name   string
		method string
		target string
		want   int
	}{
		{"person inbox", http.MethodGet, "/v1/inbox?audience=person", http.StatusOK},
		{"orchestrator inbox", http.MethodGet, "/v1/inbox?audience=orchestrator", http.StatusOK},
		// The old names are gone, without a transition.
		{"old owner inbox", http.MethodGet, "/v1/inbox?audience=owner", http.StatusBadRequest},
		{"old operator inbox", http.MethodGet, "/v1/inbox?audience=operator", http.StatusBadRequest},
		{"whole inbox", http.MethodGet, "/v1/inbox?audience=all", http.StatusOK},
		{"unknown inbox", http.MethodGet, "/v1/inbox?audience=other", http.StatusBadRequest},
		{"HEAD is checked like GET", http.MethodHead, "/v1/projects?limit=999999", http.StatusBadRequest},
		{"HEAD with a valid query passes", http.MethodHead, "/v1/projects?limit=5", http.StatusOK},
		{"GET is checked", http.MethodGet, "/v1/projects?limit=999999", http.StatusBadRequest},
		{"trailing slash is not served", http.MethodGet, "/v1/projects/?limit=999999", http.StatusNotFound},
		{"trailing slash of an item is not served", http.MethodGet, "/v1/projects/nope/", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(h, tt.method, tt.target, nil, nil)
			if tt.want == http.StatusOK && tt.method == http.MethodGet {
				checkResponse(t, rec, tt.want, `"items":[]`)
				return
			}
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}

	// The log names fields and codes, not the text of the library.
	do(h, http.MethodGet, "/v1/tasks?limit=secret-value", nil, nil)
	out := logs.String()
	if !strings.Contains(out, "limit:invalid_format") || strings.Contains(out, "secret-value") {
		t.Errorf("log of a validation failure:\n%s", out)
	}
}

func TestUnknownFieldOfAJSONBodyIsNamed(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestHandler(t, nil)
	header := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}

	body := `{"name":"x","repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000","nme":1}`
	rec := do(h, http.MethodPost, "/v1/projects", strings.NewReader(body), header)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	p := decodeProblem(t, rec)
	if p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Field != "nme" || (*p.Errors)[0].Code != gen.InvalidFormat {
		t.Errorf("errors = %+v", p.Errors)
	}
}
