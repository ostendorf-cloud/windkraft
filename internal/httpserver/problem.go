// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ProblemContentType is the media type of every error answer.
const ProblemContentType = "application/problem+json"

// Error is an error with a stable code. A handler returns it, and
// WriteProblem turns it into the answer.
type Error struct {
	// Code is the stable, machine readable code from the contract.
	Code gen.ErrorCode
	// Status overrides the status of the code when it is not zero.
	Status int
	// Title is a short, fixed text. It never holds internal details.
	Title string
	// Detail is an optional text for the person, safe to show.
	Detail string
	// Fields lists the fields that failed validation.
	Fields []gen.FieldError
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

// The errors the middleware and the router answer with.
var (
	ErrNotImplemented    = &Error{Code: gen.Internal, Status: http.StatusNotImplemented, Title: "This operation is not implemented yet"}
	ErrNotFound          = &Error{Code: gen.NotFound, Title: "The resource does not exist"}
	ErrOriginNotAllowed  = &Error{Code: gen.OriginNotAllowed, Title: "The origin is not allowed"}
	ErrHostNotAllowed    = &Error{Code: gen.ValidationFailed, Title: "The host is not allowed"}
	ErrPayloadTooLarge   = &Error{Code: gen.PayloadTooLarge, Title: "The request body is too large"}
	ErrServiceNotReady   = &Error{Code: gen.Internal, Status: http.StatusServiceUnavailable, Title: "The service is not ready"}
	errInternalDefault   = &Error{Code: gen.Internal, Title: "The server failed to handle the request"}
	errValidationDefault = &Error{Code: gen.ValidationFailed, Title: "The request is not valid"}
)

// statusOf maps a code to its HTTP status.
func statusOf(code gen.ErrorCode) int {
	switch code {
	case gen.Unauthenticated:
		return http.StatusUnauthorized
	case gen.LoginNotAllowed, gen.OriginNotAllowed:
		return http.StatusForbidden
	case gen.NotFound:
		return http.StatusNotFound
	case gen.ValidationFailed:
		return http.StatusBadRequest
	case gen.Conflict, gen.InvalidState:
		return http.StatusConflict
	case gen.PayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case gen.RateLimited:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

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
		e = errInternalDefault
	}

	status := e.Status
	if status == 0 {
		status = statusOf(e.Code)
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

// WriteProblem is the one place that writes an error answer. It logs an error
// that ends in a 5xx.
func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	p := ProblemFrom(err)
	if p.Status >= http.StatusInternalServerError && !errors.Is(err, ErrNotImplemented) {
		loggerFrom(r.Context()).ErrorContext(r.Context(), "request failed", "code", p.Code, "error", err)
	}

	body, mErr := json.Marshal(p)
	if mErr != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", ProblemContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(p.Status)
	_, _ = w.Write(body)
}

// requestError answers a request the generated code could not decode.
func requestError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteProblem(w, r, ErrPayloadTooLarge)
		return
	}
	e := *errValidationDefault
	e.Detail = err.Error()
	WriteProblem(w, r, &e)
}
