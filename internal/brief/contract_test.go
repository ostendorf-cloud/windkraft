// SPDX-License-Identifier: Elastic-2.0

package brief_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
)

// An agent can only get an enum value right when its brief names it.
func TestBriefNamesEveryEnumValueOfTheResult(t *testing.T) {
	t.Parallel()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("load the contract: %v", err)
	}
	result := spec.Components.Schemas["AgentResult"]
	if result == nil {
		t.Fatal("the contract has no schema AgentResult")
	}
	for _, schema := range []string{"work", "judgment"} {
		t.Run(schema, func(t *testing.T) {
			t.Parallel()
			in := input()
			in.ResultSchema, in.CanReturn = schema, true
			got, err := brief.Build(in)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			_, section, found := strings.Cut(got, "\n# Result\n")
			if !found {
				t.Fatalf("the brief has no result section:\n%s", got)
			}
			values := map[string][]string{}
			for name, property := range result.Value.Properties {
				// A judgment cannot create tasks or suggestions.
				if schema == "judgment" && (name == "new_tasks" || name == "suggestions" || name == "reports" || name == "duplicate_of") {
					continue
				}
				enumsOf(name, property, values)
			}
			if len(values) == 0 {
				t.Fatal("found no enum in the result of the contract")
			}
			for field, allowed := range values {
				for _, v := range allowed {
					if !strings.Contains(section, "`"+v+"`") {
						t.Errorf("the brief does not name the value %q of %s", v, field)
					}
				}
			}
		})
	}
}

// enumsOf collects the enum values of a schema and of all it holds, by field.
func enumsOf(field string, ref *openapi3.SchemaRef, into map[string][]string) {
	s := ref.Value
	for _, v := range s.Enum {
		if value := fmt.Sprint(v); !slices.Contains(into[field], value) {
			into[field] = append(into[field], value)
		}
	}
	for name, property := range s.Properties {
		enumsOf(field+"."+name, property, into)
	}
	if s.Items != nil {
		enumsOf(field+"[]", s.Items, into)
	}
	for _, part := range slices.Concat(s.AllOf, s.AnyOf, s.OneOf) {
		enumsOf(field, part, into)
	}
}
