// SPDX-License-Identifier: Elastic-2.0

package problem_test

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestNULFields(t *testing.T) {
	t.Parallel()
	invalid := func(paths ...string) []gen.FieldError {
		var out []gen.FieldError
		for _, p := range paths {
			out = append(out, gen.FieldError{Field: p, Code: gen.InvalidFormat})
		}
		return out
	}
	tests := []struct {
		name string
		doc  string
		want []gen.FieldError
	}{
		{"no NUL", `{"a":"x","b":[1,true,null,{"c":"y"}]}`, nil},
		{"a text alone", `"a\u0000"`, invalid("body")},
		{"a text of a list alone", `["x","a\u0000"]`, invalid("[1]")},
		{"a field", `{"title":"a\u0000b"}`, invalid("title")},
		{"a nested list", `{"steps":[{"name":"x"},{"name":"\u0000"}]}`, invalid("steps[1].name")},
		{"a key at the top", `{"a\u0000":1}`, invalid("body")},
		{"a key of a nested object", `{"request":{"a\u0000":"b\u0000"}}`, invalid("request")},
		{"keys in sorted order", `{"d":"\u0000","a":"\u0000","c":"\u0000","b":"\u0000"}`, invalid("a", "b", "c", "d")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var doc any
			if err := json.Unmarshal([]byte(tt.doc), &doc); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, problem.NULFields(doc)); diff != "" {
				t.Errorf("fields mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
