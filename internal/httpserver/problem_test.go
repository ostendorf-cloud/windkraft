// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func TestProblemFromCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code   gen.ErrorCode
		status int
	}{
		{gen.Unauthenticated, http.StatusUnauthorized},
		{gen.LoginNotAllowed, http.StatusForbidden},
		{gen.OriginNotAllowed, http.StatusForbidden},
		{gen.NotFound, http.StatusNotFound},
		{gen.ValidationFailed, http.StatusBadRequest},
		{gen.Conflict, http.StatusConflict},
		{gen.InvalidState, http.StatusConflict},
		{gen.PayloadTooLarge, http.StatusRequestEntityTooLarge},
		{gen.RateLimited, http.StatusTooManyRequests},
		{gen.Internal, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(string(tt.code), func(t *testing.T) {
			t.Parallel()
			p := httpserver.ProblemFrom(&httpserver.Error{Code: tt.code, Title: "title"})
			if p.Status != tt.status || p.Code != tt.code || p.Title != "title" || p.Type != "about:blank" {
				t.Errorf("ProblemFrom = %+v, want status %d", p, tt.status)
			}
		})
	}
}

func TestProblemFromKeepsFieldsAndDetail(t *testing.T) {
	t.Parallel()

	p := httpserver.ProblemFrom(fmt.Errorf("wrapped: %w", &httpserver.Error{
		Code:   gen.ValidationFailed,
		Title:  "bad",
		Detail: "look at the fields",
		Fields: []gen.FieldError{{Field: "name", Code: gen.Required}},
	}))
	if p.Detail == nil || *p.Detail != "look at the fields" {
		t.Errorf("detail = %v", p.Detail)
	}
	if p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Field != "name" {
		t.Errorf("errors = %v", p.Errors)
	}
}

func TestProblemFromHidesUnknownErrors(t *testing.T) {
	t.Parallel()

	p := httpserver.ProblemFrom(errors.New("pq: password authentication failed for user admin"))
	if p.Code != gen.Internal || p.Status != http.StatusInternalServerError {
		t.Errorf("ProblemFrom = %+v", p)
	}
	if strings.Contains(p.Title, "password") || p.Detail != nil {
		t.Errorf("internal text leaked: %+v", p)
	}
}

func TestProblemFromBodyTooLarge(t *testing.T) {
	t.Parallel()

	p := httpserver.ProblemFrom(fmt.Errorf("decode: %w", &http.MaxBytesError{Limit: 1}))
	if p.Code != gen.PayloadTooLarge || p.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("ProblemFrom = %+v", p)
	}
}

func TestWriteProblem(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	httpserver.WriteProblem(rec, req, httpserver.ErrNotFound)

	p := decodeProblem(t, rec)
	if rec.Code != http.StatusNotFound || p.Code != gen.NotFound {
		t.Errorf("answer = %d %+v", rec.Code, p)
	}
}
