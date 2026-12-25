// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Only a new result refuses an unknown field: what an earlier release stored
// stays readable and can still be performed.
func TestAStoredBodyWithAnUnknownFieldStaysReadable(t *testing.T) {
	t.Parallel()
	body := []byte(`{"body":"Hello","nope":1}`)
	if err := operations[opCreateComment].strict(body); err == nil {
		t.Error("a new result with an unknown field is accepted")
	}
	performed, err := action(gen.OrchestratorTurnAction{Operation: opCreateComment}, body)
	if err != nil {
		t.Fatal(err)
	}
	read, err := stored(sqlcgen.OrchestratorLog{Operation: opCreateComment, Source: string(gen.SourceBuiltIn), Request: body})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []Action{performed, read} {
		if c, ok := a.Body.(gen.CommentCreate); !ok || c.Body != "Hello" {
			t.Errorf("body = %#v", a.Body)
		}
	}
}
