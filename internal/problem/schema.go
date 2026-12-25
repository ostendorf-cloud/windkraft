// SPDX-License-Identifier: Elastic-2.0

package problem

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// SchemaFields converts the schema errors in err to field errors.
func SchemaFields(err error) []gen.FieldError {
	var out []gen.FieldError
	for _, se := range SchemaErrors(err) {
		path := jsonPath(se.JSONPointer())
		if se.SchemaField == "required" {
			// The pointer already ends at the missing property.
			out = append(out, gen.FieldError{Field: path, Code: gen.Required})
			continue
		}
		if strings.HasSuffix(se.Reason, "is unsupported") {
			// A property the schema does not know: name it.
			if m := quoted.FindStringSubmatch(se.Reason); m != nil {
				path = joinPath(path, m[1])
			}
		}
		if path == "" {
			path = "body"
		}
		out = append(out, gen.FieldError{Field: path, Code: FieldCode(se.SchemaField)})
	}
	return out
}

// SchemaErrors collects the schema errors in err, however deep.
func SchemaErrors(err error) []*openapi3.SchemaError {
	var out []*openapi3.SchemaError
	var walk func(error)
	walk = func(e error) {
		switch v := e.(type) { //nolint:errorlint // The walk handles each wrapper type itself.
		case nil:
		case *openapi3.SchemaError:
			// The error of an allOf names the outer field only. The errors below
			// it already hold the full path.
			if v.SchemaField == "allOf" && v.Origin != nil {
				walk(v.Origin)
				return
			}
			out = append(out, v)
		case openapi3.MultiError:
			for _, item := range v {
				walk(item)
			}
		case interface{ Unwrap() []error }:
			for _, item := range v.Unwrap() {
				walk(item)
			}
		case interface{ Unwrap() error }:
			walk(v.Unwrap())
		}
	}
	walk(err)
	return out
}

// NULFields names every text of a decoded JSON value that holds a NUL
// character, which the database cannot store. A key with one is reported at the
// object that holds it.
func NULFields(v any) []gen.FieldError {
	var out []gen.FieldError
	var walk func(path []string, v any)
	add := func(path []string) {
		field := jsonPath(path)
		if field == "" {
			field = "body"
		}
		out = append(out, gen.FieldError{Field: field, Code: gen.InvalidFormat})
	}
	walk = func(path []string, v any) {
		switch t := v.(type) {
		case string:
			if strings.ContainsRune(t, 0) {
				add(path)
			}
		case []any:
			for i, e := range t {
				walk(append(path, strconv.Itoa(i)), e)
			}
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(t)) {
				if strings.ContainsRune(k, 0) {
					add(path)
					continue
				}
				walk(append(path, k), t[k])
			}
		}
	}
	walk(nil, v)
	return out
}

// FieldCode maps the failed keyword of a schema to a field error code.
func FieldCode(schemaField string) gen.FieldErrorCode {
	switch schemaField {
	case "required":
		return gen.Required
	case "maxLength", "maxItems", "maxProperties":
		return gen.TooLong
	case "minLength", "minItems", "minProperties":
		return gen.TooShort
	case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum":
		return gen.OutOfRange
	default:
		return gen.InvalidFormat
	}
}

// jsonPath writes the pointer segments as `steps[2].name`.
func jsonPath(segments []string) string {
	var b strings.Builder
	for _, s := range segments {
		if _, err := strconv.Atoi(s); err == nil {
			b.WriteString("[" + s + "]")
			continue
		}
		if b.Len() > 0 {
			b.WriteString(".")
		}
		b.WriteString(s)
	}
	return b.String()
}

// Dedupe drops repeated field errors.
func Dedupe(in []gen.FieldError) []gen.FieldError {
	seen := map[gen.FieldError]bool{}
	out := in[:0]
	for _, f := range in {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

var quoted = regexp.MustCompile(`"([^"]+)"`)

func joinPath(base, name string) string {
	if base == "" {
		return name
	}
	return base + "." + name
}
