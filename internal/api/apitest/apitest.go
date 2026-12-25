// SPDX-License-Identifier: Elastic-2.0

// Package apitest is a fake of the API for the tests that tie a client to it.
// It answers every operation of api/openapi.yaml with the smallest value the
// schema of the response allows and records which operations were called. Only
// tests import it.
package apitest

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ID is every UUID of an answer, so that a lookup by ID finds its item.
const ID = "0192f0a0-0000-7000-8000-000000000001"

// The values of every date-time and date of an answer.
const (
	dateTime = "2026-12-20T10:00:00Z"
	date     = "2026-12-20"
)

// Fake is one fake server.
type Fake struct {
	// URL is the address a client takes as its server.
	URL string
	// Edit changes the answer of an operation, by its operationId, for a command
	// that needs a certain state. Set it before the first call.
	Edit map[string]func(any) any

	routes []route
	mu     sync.Mutex
	called map[string]bool
}

type route struct {
	method   string
	segments []string
	op       *openapi3.Operation
}

// New starts a fake and closes it when the test ends.
func New(t testing.TB) *Fake {
	t.Helper()
	f := &Fake{Edit: map[string]func(any) any{}, routes: routes(t), called: map[string]bool{}}
	// Another process on the host can call a loopback port that the fake got.
	// Only the client of this test knows the prefix, so the fake records no other request.
	prefix := "/fake-" + uuid.NewString()
	srv := httptest.NewServer(http.StripPrefix(prefix, http.HandlerFunc(f.serve)))
	t.Cleanup(srv.Close)
	f.URL = srv.URL + prefix
	return f
}

// Take returns the operations called since the last call of Take.
func (f *Fake) Take() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := maps.Clone(f.called)
	clear(f.called)
	return out
}

// Operations returns every operationId of the API description, sorted.
func Operations(t testing.TB) []string {
	t.Helper()
	var ids []string
	for _, r := range routes(t) {
		ids = append(ids, r.op.OperationID)
	}
	slices.Sort(ids)
	return ids
}

func routes(t testing.TB) []route {
	t.Helper()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var out []route
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.OperationID == "" {
				t.Fatalf("%s %s has no operationId", method, path)
			}
			out = append(out, route{method, strings.Split(path, "/"), op})
		}
	}
	return out
}

// match finds the operation of a request. The number of segments must match,
// and a fixed segment beats a parameter.
func (f *Fake) match(method, path string) (route, bool) {
	segments := strings.Split(path, "/")
	var best route
	found := false
	for _, r := range f.routes {
		if r.method != method || !fits(r.segments, segments) {
			continue
		}
		if !found || moreFixed(r.segments, best.segments) {
			best, found = r, true
		}
	}
	return best, found
}

func parameter(segment string) bool { return strings.HasPrefix(segment, "{") }

func fits(pattern, segments []string) bool {
	if len(pattern) != len(segments) {
		return false
	}
	for i, p := range pattern {
		if parameter(p) && segments[i] != "" {
			continue
		}
		if p != segments[i] {
			return false
		}
	}
	return true
}

// moreFixed compares two patterns that fit the same path: at the first segment
// where only one of them is fixed, that one wins.
func moreFixed(a, b []string) bool {
	for i := range a {
		if parameter(a[i]) != parameter(b[i]) {
			return parameter(b[i])
		}
	}
	return false
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, "/v1")
	route, found := f.match(r.Method, path)
	if !ok || !found {
		http.NotFound(w, r)
		return
	}
	id := route.op.OperationID
	f.mu.Lock()
	f.called[id] = true
	f.mu.Unlock()

	status, response := success(route.op)
	var media *openapi3.MediaType
	if response != nil {
		media = response.Content.Get("application/json")
	}
	if media == nil || media.Schema == nil {
		w.WriteHeader(status)
		return
	}
	value := sample(media.Schema.Value)
	if edit := f.Edit[id]; edit != nil {
		value = edit(value)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// success is the response with the lowest status of the operation, which is its
// success when it has one.
func success(op *openapi3.Operation) (int, *openapi3.Response) {
	responses := op.Responses.Map()
	for _, code := range slices.Sorted(maps.Keys(responses)) {
		if status, err := strconv.Atoi(code); err == nil {
			return status, responses[code].Value
		}
	}
	return http.StatusOK, nil
}

// sample is the smallest value the schema allows: an object has its required
// properties only, an array one item.
func sample(s *openapi3.Schema) any {
	switch {
	case s.Nullable:
		return nil
	case len(s.Enum) > 0:
		return s.Enum[0]
	case len(s.AllOf) > 0:
		out := map[string]any{}
		for _, part := range s.AllOf {
			v := sample(part.Value)
			object, ok := v.(map[string]any)
			if !ok {
				// allOf around one reference of another kind, to add a description.
				return v
			}
			maps.Copy(out, object)
		}
		return out
	case len(s.OneOf) > 0:
		return sample(s.OneOf[0].Value)
	case len(s.AnyOf) > 0:
		return sample(s.AnyOf[0].Value)
	case s.Type.Is(openapi3.TypeObject) || len(s.Properties) > 0:
		out := map[string]any{}
		for _, name := range s.Required {
			// A cursor would make every list command page without end.
			if p := s.Properties[name]; p != nil && name != "next_cursor" {
				out[name] = sample(p.Value)
			}
		}
		return out
	case s.Type.Is(openapi3.TypeArray):
		return []any{sample(s.Items.Value)}
	case s.Type.Is(openapi3.TypeString):
		switch s.Format {
		case "uuid":
			return ID
		case "date-time":
			return dateTime
		case "date":
			return date
		}
		return "x"
	case s.Type.Is(openapi3.TypeInteger) || s.Type.Is(openapi3.TypeNumber):
		return 1
	case s.Type.Is(openapi3.TypeBoolean):
		return false
	}
	return map[string]any{}
}
