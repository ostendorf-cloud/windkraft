// SPDX-License-Identifier: Elastic-2.0

package problem

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ContentType is the media type for JSON problem responses.
const ContentType = "application/problem+json"

// From builds the answer for an error. An error that is not an *Error
// becomes a generic internal error: its text never leaves the server.
func From(err error) gen.Problem {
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
	if len(e.Tasks) > 0 {
		p.Tasks = &e.Tasks
	}
	return p
}

// Write reports whether the request observer received the error.
func Write(w http.ResponseWriter, r *http.Request, err error) bool {
	var recorded bool
	p := From(err)
	if !errors.Is(err, ErrNotImplemented) {
		recorded = Record(r.Context(), err)
	}

	body, mErr := json.Marshal(p)
	if mErr != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return recorded
	}
	var e *Error
	if errors.As(err, &e) {
		for k, v := range e.Header {
			w.Header()[k] = v
		}
	}
	w.Header().Set("Content-Type", ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(p.Status)
	_, _ = w.Write(body)
	return recorded
}
