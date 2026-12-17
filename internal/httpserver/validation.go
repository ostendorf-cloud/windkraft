// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// validationMiddleware checks a request against the schemas of the contract:
// path and query parameters, and the body. The router attaches it to every
// operation, so it runs for exactly the requests the router serves. The
// operation comes from the pattern the router matched, so a HEAD request is
// checked like the GET it is served by. It fails closed: a request that
// matches no operation of the contract is an error of the server, never a
// pass.
func validationMiddleware(spec *openapi3.T) (Middleware, error) {
	router, err := legacy.NewRouter(spec)
	if err != nil {
		return nil, err
	}
	opts := &openapi3filter.Options{
		MultiError: true,
		// Sign-in is not checked here. The session middleware does that.
		AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
		SchemaValidationOptions: []openapi3.SchemaValidationOption{
			// Values stay out of the error text, and the IDs of the contract are checked.
			openapi3.DisableSchemaErrorDetails(),
			openapi3.WithStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562)),
		},
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			method, _, ok := strings.Cut(r.Pattern, " ")
			if !ok {
				WriteProblem(w, r, ErrInternal.WithCause(errors.New("validation: the request has no matched pattern")))
				return
			}
			// Look the operation up under the method of the pattern, then restore it.
			served := r.Method
			r.Method = method
			route, params, err := router.FindRoute(r)
			if err != nil {
				r.Method = served
				WriteProblem(w, r, ErrInternal.WithCause(errors.New("validation: the matched route is not in the contract")))
				return
			}
			err = openapi3filter.ValidateRequest(r.Context(), &openapi3filter.RequestValidationInput{
				Request: r, PathParams: params, Route: route, Options: opts,
			})
			r.Method = served
			if err != nil {
				WriteProblem(w, r, validationProblem(err))
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

var _ routers.Router = (*legacy.Router)(nil)

// validationProblem turns a validation failure into a Problem. Text of the
// library stays in the cause. The answer names fields and codes only.
func validationProblem(err error) *Error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return ErrPayloadTooLarge.WithCause(err)
	}

	e := validationProblemFields(err)
	// The log gets the fields and codes. The text of the library can quote
	// request values.
	if len(e.Fields) > 0 {
		parts := make([]string, 0, len(e.Fields))
		for _, f := range e.Fields {
			parts = append(parts, f.Field+":"+string(f.Code))
		}
		e.Err = errors.New("validation failed: " + strings.Join(parts, ", "))
	} else {
		e.Err = fmt.Errorf("validation failed: the request could not be read (%T)", err)
	}
	return e
}

func validationProblemFields(err error) *Error {
	e := ErrValidation.WithCause(nil)
	var reqErr *openapi3filter.RequestError
	if !errors.As(err, &reqErr) {
		var multi openapi3.MultiError
		if errors.As(err, &multi) {
			for _, item := range multi {
				e.Fields = append(e.Fields, fieldErrors(item)...)
			}
		}
		if len(e.Fields) == 0 {
			e.Detail = "The request could not be read."
		}
		return e
	}

	switch {
	case reqErr.Parameter != nil:
		e.Fields = parameterFields(reqErr)
	case reqErr.RequestBody != nil:
		e.Fields = bodyFields(reqErr)
	}
	if len(e.Fields) == 0 {
		e.Detail = "The request could not be read."
	}
	return e
}

func parameterFields(reqErr *openapi3filter.RequestError) []gen.FieldError {
	name := reqErr.Parameter.Name
	var fields []gen.FieldError
	for _, se := range schemaErrors(reqErr.Err) {
		fields = append(fields, gen.FieldError{Field: name, Code: fieldCode(se.SchemaField)})
	}
	if len(fields) == 0 {
		code := gen.InvalidFormat
		if mentionsRequired(reqErr) {
			code = gen.Required
		}
		fields = append(fields, gen.FieldError{Field: name, Code: code})
	}
	return dedupe(fields)
}

func bodyFields(reqErr *openapi3filter.RequestError) []gen.FieldError {
	var fields []gen.FieldError
	for _, se := range schemaErrors(reqErr.Err) {
		fields = append(fields, fieldErrors(se)...)
	}
	if len(fields) == 0 {
		code := gen.InvalidFormat
		// An empty body is a missing body.
		if mentionsRequired(reqErr) || errors.Is(reqErr.Err, io.EOF) {
			code = gen.Required
		}
		fields = append(fields, gen.FieldError{Field: "body", Code: code})
	}
	return dedupe(fields)
}

// fieldErrors converts one schema error to a field error.
func fieldErrors(err error) []gen.FieldError {
	var out []gen.FieldError
	for _, se := range schemaErrors(err) {
		path := jsonPath(se.JSONPointer())
		if se.SchemaField == "required" {
			// The pointer already ends at the missing property.
			out = append(out, gen.FieldError{Field: path, Code: gen.Required})
			continue
		}
		if path == "" {
			path = "body"
		}
		out = append(out, gen.FieldError{Field: path, Code: fieldCode(se.SchemaField)})
	}
	return out
}

// schemaErrors collects the schema errors in err, however deep.
func schemaErrors(err error) []*openapi3.SchemaError {
	var out []*openapi3.SchemaError
	var walk func(error)
	walk = func(e error) {
		switch v := e.(type) { //nolint:errorlint // The walk handles each wrapper type itself.
		case nil:
		case *openapi3.SchemaError:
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

func fieldCode(schemaField string) gen.FieldErrorCode {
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

func dedupe(in []gen.FieldError) []gen.FieldError {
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

// mentionsRequired reports whether the library says a value is missing. The
// text is only read here, never sent.
func mentionsRequired(reqErr *openapi3filter.RequestError) bool {
	text := reqErr.Reason
	if reqErr.Err != nil {
		text += " " + reqErr.Err.Error()
	}
	return strings.Contains(text, "required") || strings.Contains(text, "missing")
}
