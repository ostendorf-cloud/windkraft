// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ProblemContentType is the media type of every error answer.
const ProblemContentType = "application/problem+json"

// StatusByCode is the one table of HTTP statuses for the error codes of the
// contract. docs/reference/errors.md lists the same table, and a test keeps
// both in step with the contract.
var StatusByCode = map[gen.ErrorCode]int{
	gen.Unauthenticated:  http.StatusUnauthorized,
	gen.LoginNotAllowed:  http.StatusForbidden,
	gen.OriginNotAllowed: http.StatusForbidden,
	gen.NotFound:         http.StatusNotFound,
	gen.ValidationFailed: http.StatusBadRequest,
	gen.Conflict:         http.StatusConflict,
	gen.InvalidState:     http.StatusConflict,
	gen.PayloadTooLarge:  http.StatusRequestEntityTooLarge,
	gen.RateLimited:      http.StatusTooManyRequests,
	gen.Internal:         http.StatusInternalServerError,
}

// Error is an error with a stable code. A handler returns it, and
// WriteProblem turns it into the answer.
type Error struct {
	// Code is the stable, machine readable code from the contract.
	Code gen.ErrorCode
	// Status overrides the status of the code when it is not zero.
	Status int
	// Title is a short, fixed text. It never holds internal details.
	Title string
	// Detail is an optional fixed text for the person, safe to show.
	Detail string
	// Fields lists the fields that failed validation.
	Fields []gen.FieldError
	// Header holds extra response headers, for example Allow.
	Header http.Header
	// Err is the cause. It is logged and never sent.
	Err error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.Err != nil {
		return string(e.Code) + ": " + e.Title + ": " + e.Err.Error()
	}
	return string(e.Code) + ": " + e.Title
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// WithCause returns a copy of e that carries err as its cause.
func (e *Error) WithCause(err error) *Error {
	c := *e
	c.Err = err
	return &c
}

// The errors the middleware and the router answer with.
var (
	ErrNotImplemented   = &Error{Code: gen.Internal, Status: http.StatusNotImplemented, Title: "This operation is not implemented yet"}
	ErrNotFound         = &Error{Code: gen.NotFound, Title: "The resource does not exist"}
	ErrMethodNotAllowed = &Error{Code: gen.NotFound, Status: http.StatusMethodNotAllowed, Title: "The method is not allowed for this resource"}
	ErrOriginNotAllowed = &Error{Code: gen.OriginNotAllowed, Title: "The origin is not allowed"}
	ErrHostNotAllowed   = &Error{Code: gen.ValidationFailed, Status: http.StatusMisdirectedRequest, Title: "The host is not allowed"}
	ErrPayloadTooLarge  = &Error{Code: gen.PayloadTooLarge, Title: "The request body is too large"}
	ErrServiceNotReady  = &Error{Code: gen.Internal, Status: http.StatusServiceUnavailable, Title: "The service is not ready"}
	ErrInternal         = &Error{Code: gen.Internal, Title: "The server failed to handle the request"}
	ErrValidation       = &Error{Code: gen.ValidationFailed, Title: "The request is not valid"}
)

// ProblemFrom builds the answer for an error. An error that is not an *Error
// becomes a generic internal error: its text never leaves the server.
func ProblemFrom(err error) gen.Problem {
	var e *Error
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &e):
	case errors.As(err, &tooLarge):
		e = ErrPayloadTooLarge
	default:
		e = ErrInternal
	}

	status := e.Status
	if status == 0 {
		status = StatusByCode[e.Code]
	}
	if status == 0 {
		status = http.StatusInternalServerError
	}
	p := gen.Problem{Type: "about:blank", Title: e.Title, Status: status, Code: e.Code}
	if e.Detail != "" {
		p.Detail = &e.Detail
	}
	if len(e.Fields) > 0 {
		p.Errors = &e.Fields
	}
	return p
}

// WriteProblem is the one place that writes an error answer. It hands the
// cause to the request log line, which is written once per request.
func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	p := ProblemFrom(err)
	if st := stateFrom(r.Context()); st != nil && !errors.Is(err, ErrNotImplemented) {
		st.err = err
	}

	body, mErr := json.Marshal(p)
	if mErr != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var e *Error
	if errors.As(err, &e) {
		for k, v := range e.Header {
			w.Header()[k] = v
		}
	}
	w.Header().Set("Content-Type", ProblemContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(p.Status)
	_, _ = w.Write(body)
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

func stateFrom(ctx context.Context) *requestState {
	st, _ := ctx.Value(keyState).(*requestState)
	return st
}
