// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// ProblemContentType is the media type of every error answer.
const ProblemContentType = problem.ContentType

// StatusByCode is the table of statuses per error code. It lives in package problem.
var StatusByCode = problem.StatusByCode

// Error is the error of a handler. It lives in package problem.
type Error = problem.Error

// The errors the edge answers with.
var (
	ErrNotImplemented   = problem.ErrNotImplemented
	ErrNotFound         = problem.ErrNotFound
	ErrForbidden        = problem.ErrForbidden
	ErrMethodNotAllowed = problem.ErrMethodNotAllowed
	ErrOriginNotAllowed = problem.ErrOriginNotAllowed
	ErrHostNotAllowed   = problem.ErrHostNotAllowed
	ErrPayloadTooLarge  = problem.ErrPayloadTooLarge
	ErrServiceNotReady  = problem.ErrServiceNotReady
	ErrInternal         = problem.ErrInternal
	ErrValidation       = problem.ErrValidation
	ErrTokenLimit       = problem.ErrTokenLimit
)

// ProblemFrom maps unknown errors to a generic internal failure.
func ProblemFrom(err error) gen.Problem { return problem.From(err) }

// WriteProblem sends a problem response and reports its cause to the request log.
func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	problem.Write(w, r, err)
}

// requestError answers a request the generated code could not decode. The
// cause goes to the log, never into the answer.
func requestError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteProblem(w, r, ErrPayloadTooLarge.WithCause(err))
		return
	}
	e := *ErrValidation
	var invalid *gen.InvalidParamFormatError
	var required *gen.RequiredParamError
	var requiredHeader *gen.RequiredHeaderError
	var unmarshal *gen.UnmarshalingParamError
	var tooMany *gen.TooManyValuesForParamError
	switch {
	case errors.As(err, &invalid):
		e.Fields = []gen.FieldError{{Field: invalid.ParamName, Code: gen.InvalidFormat}}
	case errors.As(err, &unmarshal):
		e.Fields = []gen.FieldError{{Field: unmarshal.ParamName, Code: gen.InvalidFormat}}
	case errors.As(err, &tooMany):
		e.Fields = []gen.FieldError{{Field: tooMany.ParamName, Code: gen.InvalidFormat}}
	case errors.As(err, &required):
		e.Fields = []gen.FieldError{{Field: required.ParamName, Code: gen.Required}}
	case errors.As(err, &requiredHeader):
		e.Fields = []gen.FieldError{{Field: requiredHeader.ParamName, Code: gen.Required}}
	default:
		e.Detail = "The request could not be read."
	}
	// The text of the decoder can quote request values: log the type only.
	e.Err = fmt.Errorf("request could not be decoded (%T)", err)
	if len(e.Fields) > 0 {
		e.Err = fmt.Errorf("request could not be decoded: %s:%s", e.Fields[0].Field, e.Fields[0].Code)
	}
	WriteProblem(w, r, &e)
}

// requestState carries what the request log line needs from deeper layers.
type requestState struct {
	err error
}
