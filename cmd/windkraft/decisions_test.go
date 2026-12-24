// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestDecisionsCommands(t *testing.T) {
	t.Parallel()
	f, srv := statusFake(t)
	id := uuid.New()
	var queries []string
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		var body any
		switch r.URL.Path {
		case "/v1/decisions":
			queries = append(queries, r.URL.RawQuery)
			body = gen.DecisionList{Items: []gen.Decision{{
				Id: id, Number: 7, Title: "Render\x1b[2J on the server", Status: "accepted", Scope: "global",
				Path: "decisions/0007-render.md", RepositoryUrl: "https://github.com/example/platform",
			}}}
		case "/v1/decisions/" + id.String():
			body = gen.DecisionDetail{Id: id, Number: 7, Title: "Render on the server", Status: "accepted", Body: "Phones are slow.\x1b[2J"}
		default:
			return prev(w, r)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
		return true
	}

	for _, args := range [][]string{
		{"decisions", "list", "--scope", "global", "--status", "accepted"},
		{"decisions", "search", "phone", "width"},
		{"decisions", "show", id.String()},
	} {
		r := run(t, envFor(srv), "", args...)
		if r.code != 0 {
			t.Fatalf("%v: exit %d: %s", args, r.code, r.errOut)
		}
		if !strings.Contains(r.out, "on the server") || strings.Contains(r.out, "\x1b") {
			t.Errorf("%v: %q", args, r.out)
		}
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "scope=global") || !strings.Contains(queries[0], "status=accepted") || !strings.Contains(queries[1], "q=phone+width") {
		t.Errorf("queries = %q", queries)
	}
}
