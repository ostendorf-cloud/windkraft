// SPDX-License-Identifier: Elastic-2.0

// Package problem holds the error a handler returns for the HTTP edge. The
// edge turns it into an application/problem+json answer with a stable code.
package problem

import (
	"net/http"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// StatusByCode is the one table of HTTP statuses for the error codes of the
// contract. docs/04.reference/6.errors.md lists the same table, and a test keeps
// both in step with the contract.
var StatusByCode = map[gen.ErrorCode]int{
	gen.Unauthenticated:   http.StatusUnauthorized,
	gen.SessionRequired:   http.StatusForbidden,
	gen.TokenLimitReached: http.StatusConflict,
	gen.LoginNotAllowed:   http.StatusForbidden,
	gen.OriginNotAllowed:  http.StatusForbidden,
	gen.Forbidden:         http.StatusForbidden,
	gen.NotFound:          http.StatusNotFound,
	gen.ValidationFailed:  http.StatusBadRequest,
	gen.ProgramMissing:    http.StatusUnprocessableEntity,
	gen.Conflict:          http.StatusConflict,
	gen.InvalidState:      http.StatusConflict,
	gen.CommitsMayBeLost:  http.StatusConflict,
	gen.BuiltInWorkflow:   http.StatusConflict,
	gen.PayloadTooLarge:   http.StatusRequestEntityTooLarge,
	gen.RateLimited:       http.StatusTooManyRequests,
	gen.Internal:          http.StatusInternalServerError,
}

// Error is an error with a stable code. A handler returns it, and the edge
// turns it into the answer.
type Error struct {
	// Code is the stable, machine readable code from the contract.
	Code gen.ErrorCode
	// Status overrides the status of the code when it is not zero.
	Status int
	// Title is a short, fixed text. It never holds internal details.
	Title string
	// Detail is an optional fixed text for the person, safe to show. It holds
	// the reason of a conflict or an invalid state.
	Detail string
	// Fields lists the fields that failed validation.
	Fields []gen.FieldError
	// Tasks names the tasks the error is about.
	Tasks []gen.ProblemTask
	// Header holds extra response headers, for example Allow.
	Header http.Header
	// Err is the cause. It is logged and never sent.
	Err error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.Err != nil {
		return string(e.Code) + ": " + e.Reason() + ": " + e.Err.Error()
	}
	return string(e.Code) + ": " + e.Reason()
}

// Reason is the text that says why: the detail, or the title when there is none.
func (e *Error) Reason() string {
	if e.Detail != "" {
		return e.Detail
	}
	return e.Title
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// WithCause returns a copy of e that carries err as its cause.
func (e *Error) WithCause(err error) *Error {
	c := *e
	c.Err = err
	return &c
}

// The errors the edge and the handlers answer with.
var (
	ErrNotImplemented   = &Error{Code: gen.Internal, Status: http.StatusNotImplemented, Title: "This operation is not implemented yet"}
	ErrUnauthenticated  = &Error{Code: gen.Unauthenticated, Title: "Sign in to use the API"}
	ErrForbidden        = &Error{Code: gen.Forbidden, Title: "This token may not use this route"}
	ErrNotFound         = &Error{Code: gen.NotFound, Title: "The resource does not exist"}
	ErrMethodNotAllowed = &Error{Code: gen.NotFound, Status: http.StatusMethodNotAllowed, Title: "The method is not allowed for this resource"}
	ErrOriginNotAllowed = &Error{Code: gen.OriginNotAllowed, Title: "The origin is not allowed"}
	ErrHostNotAllowed   = &Error{Code: gen.ValidationFailed, Status: http.StatusMisdirectedRequest, Title: "The host is not allowed"}
	ErrPayloadTooLarge  = &Error{Code: gen.PayloadTooLarge, Title: "The request body is too large"}
	ErrServiceNotReady  = &Error{Code: gen.Internal, Status: http.StatusServiceUnavailable, Title: "The service is not ready"}
	ErrInternal         = &Error{Code: gen.Internal, Title: "The server failed to handle the request"}
	ErrValidation       = &Error{Code: gen.ValidationFailed, Title: "The request is not valid"}
	ErrConflict         = &Error{Code: gen.Conflict, Title: "The resource changed in the meantime"}
	ErrInvalidState     = &Error{Code: gen.InvalidState, Title: "The action is not valid in the current state"}
	ErrSessionRequired  = &Error{Code: gen.SessionRequired, Title: "Sign in with the web app to do this"}
	ErrTokenLimit       = &Error{Code: gen.TokenLimitReached, Title: "The limit of API tokens is reached"}
)

// Invalid builds a validation error that names fields.
func Invalid(fields ...gen.FieldError) *Error {
	e := *ErrValidation
	e.Fields = fields
	return &e
}

// Field builds one field error.
func Field(field string, code gen.FieldErrorCode) gen.FieldError {
	return gen.FieldError{Field: field, Code: code}
}

// FieldWithDetail builds one field error with a detail, for example the name
// that was not found.
func FieldWithDetail(field string, code gen.FieldErrorCode, detail string) gen.FieldError {
	return gen.FieldError{Field: field, Code: code, Detail: &detail}
}

// Conflict builds a conflict with its reason as the detail. The title of
// ErrConflict claims a change in the meantime, which most reasons are not.
func Conflict(reason string) *Error {
	e := *ErrConflict
	e.Title = "The request conflicts with the current state"
	e.Detail = reason
	return &e
}

// CommitsMayBeLost refuses a delete of a runner that was not confirmed and
// names the tasks whose commits could be lost.
func CommitsMayBeLost(tasks []gen.ProblemTask) *Error {
	return &Error{
		Code: gen.CommitsMayBeLost, Title: "Commits that were never pushed could be lost",
		Detail: "The last run of these tasks did not succeed. Confirm the delete to go on.", Tasks: tasks,
	}
}

// InvalidState builds an invalid state error with its reason as the detail.
func InvalidState(reason string) *Error {
	e := *ErrInvalidState
	e.Detail = reason
	return &e
}
