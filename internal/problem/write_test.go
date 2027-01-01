// SPDX-License-Identifier: Elastic-2.0

package problem_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestWrite(t *testing.T) {
	t.Parallel()
	cause := errors.New("private cause")
	typed := &problem.Error{
		Code: gen.RateLimited, Title: "Wait", Status: 503, Detail: "Try again",
		Fields: []gen.FieldError{problem.Field("offset", gen.InvalidFormat)}, Tasks: []gen.ProblemTask{{Number: 1}},
		Header: http.Header{"Retry-After": {"10"}}, Err: cause,
	}
	for _, tt := range []struct {
		name   string
		err    error
		status int
		code   gen.ErrorCode
	}{
		{"override", typed, 503, gen.RateLimited},
		{"unknown", cause, 500, gen.Internal},
		{"size", &http.MaxBytesError{Limit: 1}, 413, gen.PayloadTooLarge},
		{"unimplemented", problem.ErrNotImplemented, 501, gen.Internal},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			ctx := problem.WithRecord(t.Context(), func(err error) {
				calls++
				if !errors.Is(err, tt.err) {
					t.Error("lost original error")
				}
			})
			rec := httptest.NewRecorder()
			recorded := problem.Write(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil), tt.err)
			want := 1
			if errors.Is(tt.err, problem.ErrNotImplemented) {
				want = 0
			}
			if calls != want || recorded != (want == 1) {
				t.Errorf("calls %d, recorded %t", calls, recorded)
			}
			var p gen.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tt.status || p.Status != tt.status || p.Code != tt.code || p.Type != "about:blank" ||
				strings.Contains(rec.Body.String(), cause.Error()) ||
				rec.Header().Get("Content-Type") != "application/problem+json" || rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
				t.Errorf("unexpected response: %v %s", rec.Header(), rec.Body)
			}
			if errors.Is(tt.err, typed) && (rec.Header().Get("Retry-After") != "10" || !cmp.Equal(p.Detail, &typed.Detail) ||
				!cmp.Equal(p.Errors, &typed.Fields) || !cmp.Equal(p.Tasks, &typed.Tasks)) {
				t.Errorf("lost problem data: %v %s", rec.Header(), rec.Body)
			}
		})
	}
}
