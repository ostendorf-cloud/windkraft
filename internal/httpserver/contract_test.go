// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// The contract is parsed once per process, and every handler still refuses a
// property the schema does not name.
func TestEveryHandlerRefusesUnknownProperties(t *testing.T) {
	t.Parallel()
	first, _, _ := newTestHandler(t, nil)
	second, _, _ := newTestHandler(t, nil)
	header := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}
	body := `{"name":"x","repository_url":"https://github.com/example/repo","workflow_id":"0190a000-0000-7000-8000-000000000000","color":"red"}`

	for name, h := range map[string]http.Handler{"first": first, "second": second} {
		resp := do(h, http.MethodPost, "/v1/projects", strings.NewReader(body), header)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400: %s", name, resp.Code, resp.Body.String())
		}
		p := decodeProblem(t, resp)
		if p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Field != "color" {
			t.Errorf("%s: errors = %v, want one for color", name, p.Errors)
		}
	}
}

// The server makes its copy of the contract refuse unknown properties. The
// YAML import checks against its own copy: the schema lets the two unknown
// properties pass and the strict decoder names the first one. With the copy of
// the server the schema would name both.
func TestImportKeepsItsOwnContract(t *testing.T) {
	t.Parallel()
	newTestHandler(t, nil)
	h, err := workflow.NewHandlers(nil, nil, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	yaml := "name: x\ncolor: red\nshape: round\nsteps:\n" +
		"  - {key: review, name: Review, type: human, outcomes: [{key: approve, to: done}]}\n"

	_, err = h.ImportWorkflow(t.Context(), gen.ImportWorkflowRequestObject{Body: strings.NewReader(yaml)})

	var got *problem.Error
	if !errors.As(err, &got) {
		t.Fatalf("err = %v, want a problem", err)
	}
	want := []gen.FieldError{{Field: "color", Code: gen.InvalidFormat}}
	if diff := cmp.Diff(want, got.Fields); diff != "" {
		t.Errorf("errors mismatch (-want +got):\n%s", diff)
	}
}
