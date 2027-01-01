// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

// handByHand are the operations the server mounts by hand later.
var handByHand = []string{"watchRunTerminal", "connectRunner", "watchEvents", "receiveGitHubHook", "receiveGitHubChecksHook", "receiveLinearHook"}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// buildRequest makes a valid request for an operation: path parameters, the
// required query parameters and a body that fits the schema.
func buildRequest(t *testing.T, path string, item *openapi3.PathItem, op *openapi3.Operation) (target string, body io.Reader, header map[string]string) {
	t.Helper()
	// A parameter with an example, such as a version, is not an ID.
	for _, p := range append(slices.Clone(item.Parameters), op.Parameters...) {
		if p.Value.In == "path" && p.Value.Schema.Value.Example != nil {
			path = strings.ReplaceAll(path, "{"+p.Value.Name+"}", toString(p.Value.Schema.Value.Example))
		}
	}
	target = "/v1" + path
	for _, p := range append(slices.Clone(item.Parameters), op.Parameters...) {
		if p.Value.In == "path" && p.Value.Schema.Value.Type.Is("integer") {
			target = strings.ReplaceAll(target, "{"+p.Value.Name+"}", "1")
		}
	}
	target = pathParam.ReplaceAllString(target, sampleUUID)
	header = map[string]string{"Origin": testOrigin}

	query := url.Values{}
	for _, p := range append(slices.Clone(item.Parameters), op.Parameters...) {
		if p.Value.In == "query" && p.Value.Required {
			query.Set(p.Value.Name, toString(sample(p.Value.Schema)))
		}
	}
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	if op.RequestBody != nil && op.RequestBody.Value != nil {
		for mediaType, content := range op.RequestBody.Value.Content {
			header["Content-Type"] = mediaType
			v := sample(content.Schema)
			if s, ok := v.(string); ok && !strings.HasSuffix(mediaType, "json") {
				return target, strings.NewReader(s), header
			}
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("encode the sample body: %v", err)
			}
			return target, bytes.NewReader(raw), header
		}
	}
	return target, nil, header
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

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
			// Server answers this one itself, from a setting: see TestGetInstance.
			if op.OperationID == "getInstance" {
				continue
			}
			t.Run(op.OperationID, func(t *testing.T) {
				target, body, header := buildRequest(t, path, item, op)
				rec := do(h, method, target, body, header)

				if rec.Code != http.StatusNotImplemented {
					t.Fatalf("%s %s = %d, want 501: %s", method, target, rec.Code, rec.Body.String())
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

	for _, path := range []string{"/v1/events", "/v1/runner/connect", "/v1/runs/0190a000-0000-7000-8000-000000000000/terminal"} {
		if rec := do(h, http.MethodGet, path, nil, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 until it is mounted by hand", path, rec.Code)
		}
	}
}

func TestMetricsUseRouteTemplatesAndBoundedMethods(t *testing.T) {
	t.Parallel()
	h, _, metrics := newTestHandler(t, nil)

	do(h, http.MethodGet, "/v1/projects/0190a000-0000-7000-8000-000000000000", nil, nil)
	do(h, http.MethodGet, "/random/0190a000", nil, nil)
	do(h, "MADE-UP-METHOD", "/v1/projects", nil, nil)
	do(h, "ANOTHER", "/healthz", nil, nil)

	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	out := rec.Body.String()

	for _, want := range []string{
		`windkraft_http_requests_total{method="GET",route="GET /v1/projects/{project_id}",status="501"} 1`,
		`windkraft_http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`windkraft_http_requests_total{method="other",route="unmatched",status="405"} 2`,
		`windkraft_http_request_duration_seconds_bucket{method="GET",route="GET /v1/projects/{project_id}"`,
		"go_goroutines",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	for _, leak := range []string{"0190a000", "MADE-UP", "ANOTHER"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q reached a metric label", leak)
		}
	}
}

func TestChecksHookContract(t *testing.T) {
	t.Parallel()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	item := spec.Paths.Find("/hooks/github-checks")
	if item == nil || item.Post == nil || item.Post.OperationID != "receiveGitHubChecksHook" {
		t.Fatal("missing POST /hooks/github-checks as receiveGitHubChecksHook")
	}
	op := item.Post
	if op.Security == nil || len(*op.Security) != 0 || op.Responses.Status(202) == nil || len(op.Responses.Status(202).Value.Content) != 0 {
		t.Error("the signed hook needs no session and returns an empty 202")
	}
}

func TestStatusTableCoversEveryErrorCode(t *testing.T) {
	t.Parallel()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for code, status := range httpserver.StatusByCode {
		statuses[string(code)] = strconv.Itoa(status)
	}
	for _, schema := range []string{"ErrorCode", "FieldErrorCode"} {
		want := map[string]string{}
		for _, v := range spec.Components.Schemas[schema].Value.Enum {
			code, ok := v.(string)
			if _, duplicate := want[code]; !ok || duplicate {
				t.Fatalf("invalid or duplicate %s %v", schema, v)
			}
			if schema == "ErrorCode" {
				want[code] = statuses[code]
			} else {
				want[code] = ""
			}
		}
		if schema == "ErrorCode" {
			if diff := cmp.Diff(want, statuses); diff != "" {
				t.Errorf("status table (-contract +server):\n%s", diff)
			}
		}
		for _, language := range []string{"", "de"} {
			file := filepath.Join("..", "..", "docs", language, "04.reference", "6.errors.md")
			got := documentedErrors(t, file, schema == "ErrorCode")
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s %s (-contract +reference):\n%s", file, schema, diff)
			}
		}
	}
}

func documentedErrors(t *testing.T, file string, withStatus bool) map[string]string {
	t.Helper()
	doc, err := os.ReadFile(file) //nolint:gosec // The test names both reference files.
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	active := false
	for line := range strings.SplitSeq(string(doc), "\n") {
		if strings.HasPrefix(line, "| Code |") {
			active = strings.HasPrefix(line, "| Code | Status |") == withStatus
			continue
		}
		if !strings.HasPrefix(line, "|") {
			active = false
		}
		if !active || strings.HasPrefix(line, "|---") {
			continue
		}
		cells := strings.Split(line, "|")
		code := strings.Trim(strings.TrimSpace(cells[1]), "`")
		if _, ok := got[code]; ok {
			t.Errorf("%s repeats %s", file, code)
		}
		got[code] = ""
		if withStatus && len(cells) > 2 {
			got[code] = strings.TrimSpace(cells[2])
		}
	}
	return got
}

var guideCall = regexp.MustCompile("`((?:GET|HEAD|POST|PUT|PATCH|DELETE) /[^`]*)`")

// The token guide holds the one list of the calls that need a session.
func TestTheTokenGuideListsEveryCallThatNeedsASession(t *testing.T) {
	t.Parallel()

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("load the embedded spec: %v", err)
	}
	want := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.Security == nil {
				continue
			}
			lists := func(scheme string) bool {
				return slices.ContainsFunc(*op.Security, func(r openapi3.SecurityRequirement) bool {
					_, ok := r[scheme]
					return ok
				})
			}
			if lists("session") && !lists("token") {
				want[method+" "+path] = true
			}
		}
	}
	for language, heading := range map[string]string{"": "What a token cannot do", "de": "Was ein Token nicht kann"} {
		file := filepath.Join("docs", language, "02.guides", "8.use-api-tokens.md")
		doc, err := os.ReadFile(filepath.Join("..", "..", file)) //nolint:gosec // The test names the files itself.
		if err != nil {
			t.Fatalf("read the guide: %v", err)
		}
		_, section, ok := strings.Cut(string(doc), "\n## "+heading+"\n")
		if !ok {
			t.Fatalf("%s lacks the section %q", file, heading)
		}
		section, _, _ = strings.Cut(section, "\n## ")
		listed := map[string]bool{}
		for _, m := range guideCall.FindAllStringSubmatch(section, -1) {
			listed[m[1]] = true
		}
		for call := range want {
			if !listed[call] {
				t.Errorf("%s: %q lacks `%s`", file, heading, call)
			}
		}
		for call := range listed {
			if !want[call] {
				t.Errorf("%s: %q lists `%s`, which does not need a session in the contract", file, heading, call)
			}
		}
	}
}
