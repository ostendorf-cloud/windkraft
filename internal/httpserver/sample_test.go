// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

const sampleUUID = "0190a000-0000-7000-8000-000000000000"

// sample builds a small value that satisfies a schema, so the route walk can
// send valid requests. It uses the example, the default or the first enum
// value when the schema has one, and the required properties otherwise.
func sample(ref *openapi3.SchemaRef) any {
	if ref == nil || ref.Value == nil {
		return nil
	}
	s := ref.Value
	switch {
	case s.Example != nil:
		return s.Example
	case s.Default != nil:
		return s.Default
	case len(s.Enum) > 0:
		return s.Enum[0]
	case len(s.AllOf) > 0:
		merged := map[string]any{}
		for _, part := range s.AllOf {
			if m, ok := sample(part).(map[string]any); ok {
				for k, v := range m {
					merged[k] = v
				}
			}
		}
		return merged
	case len(s.OneOf) > 0:
		return sample(s.OneOf[0])
	case len(s.AnyOf) > 0:
		return sample(s.AnyOf[0])
	}

	switch {
	case s.Type.Is("object"):
		obj := map[string]any{}
		for _, name := range s.Required {
			obj[name] = sample(s.Properties[name])
		}
		return obj
	case s.Type.Is("array"):
		items := make([]any, 0, s.MinItems)
		for range s.MinItems {
			items = append(items, sample(s.Items))
		}
		return items
	case s.Type.Is("integer"):
		if s.Min != nil {
			return int(*s.Min)
		}
		return 1
	case s.Type.Is("number"):
		return 1.0
	case s.Type.Is("boolean"):
		return false
	}

	switch s.Format {
	case "uuid":
		return sampleUUID
	case "date-time":
		return "2026-01-01T00:00:00Z"
	case "uri":
		return "https://example.com/a"
	}
	var b strings.Builder
	for range max(s.MinLength, 1) {
		b.WriteByte('a')
	}
	return b.String()
}
